package probe

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func sceneTestZip(t *testing.T, raw []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	if _, e := z.Write(raw); e != nil {
		t.Fatal(e)
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func sceneTestAsset(t *testing.T) ([]byte, []byte) {
	raw := append([]byte("QSA2"), make([]byte, 32)...)
	raw = binary.LittleEndian.AppendUint16(raw, 2)
	raw = binary.LittleEndian.AppendUint16(raw, 2)
	raw = append(raw, []byte("RGBA")...)
	raw = append(raw, bytes.Repeat([]byte{18, 151, 230, 255}, 4)...)
	id := sha256.Sum256(raw[36:])
	copy(raw[4:36], id[:])
	return raw, sceneTestZip(t, raw)
}
func sceneTestCommand(kind, primitive byte, flags uint16, x, y, w, h uint16, id []byte, n uint16) []byte {
	cmd := make([]byte, 66)
	cmd[0] = kind
	cmd[1] = primitive
	binary.LittleEndian.PutUint16(cmd[2:], flags)
	if kind == 1 {
		copy(cmd[4:16], []byte{5, 6, 8, 4, 0, 108, 4, 2, 3, 4, 2, 3})
	}
	binary.LittleEndian.PutUint32(cmd[16:], 0xff70c0ff)
	for i, v := range []uint16{x, y, w, h} {
		binary.LittleEndian.PutUint16(cmd[20+i*2:], v)
	}
	binary.LittleEndian.PutUint32(cmd[28:], math.Float32bits(1))
	copy(cmd[32:64], id)
	binary.LittleEndian.PutUint16(cmd[64:], n)
	return cmd
}
func sceneTestFrame(seq uint32, id []byte) []byte {
	raw := []byte("QSC2")
	raw = binary.LittleEndian.AppendUint32(raw, seq)
	for _, v := range []uint16{800, 600, 2, 0, 0, 0} {
		raw = binary.LittleEndian.AppendUint16(raw, v)
	}
	raw = append(raw, sceneTestCommand(0, 0, 48, 0, 0, 800, 600, nil, 0)...)
	raw = append(raw, sceneTestCommand(1, 5, 17, 640, 30, 160, 540, id, 4)...)
	for _, p := range [][5]float32{{640, 30, 1, 0, 0}, {800, 30, 1, 1, 0}, {640, 570, 1, 0, 1}, {800, 570, 1, 1, 1}} {
		for _, v := range p {
			raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(v))
		}
		raw = binary.LittleEndian.AppendUint32(raw, 0xffffffff)
	}
	return raw
}
func sceneTestUpload(t *testing.T, s *Server, ticket string, kind byte, id uint32, encoded []byte, chunk int) byte {
	t.Helper()
	var response byte
	for at := 0; at < len(encoded); at += chunk {
		end := at + chunk
		if end > len(encoded) {
			end = len(encoded)
		}
		body := []byte{kind}
		body = binary.BigEndian.AppendUint32(body, id)
		body = binary.BigEndian.AppendUint32(body, uint32(len(encoded)))
		body = binary.BigEndian.AppendUint32(body, uint32(at))
		body = append(body, encoded[at:end]...)
		r := s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'G', body))
		if len(r) != 1 {
			t.Fatal(r)
		}
		response = r[0]
		if response == 'E' || response == 'R' {
			return response
		}
	}
	return response
}
func TestSceneAssetAndCompleteRightPanelValidation(t *testing.T) {
	raw, encoded := sceneTestAsset(t)
	id, asset, err := sceneDecodeAsset(encoded)
	if err != nil || id != hex.EncodeToString(raw[4:36]) || asset.pixels != 16 {
		t.Fatal(id, asset, err)
	}
	for _, bad := range [][]byte{append(append([]byte(nil), encoded...), 0), sceneTestZip(t, []byte("QSA2")), sceneTestZip(t, bytes.Repeat([]byte{0}, sceneMaxAsset+1))} {
		if _, _, e := sceneDecodeAsset(bad); e == nil {
			t.Fatal("invalid asset accepted")
		}
	}
	altered := append([]byte(nil), raw...)
	altered[44] ^= 1
	if _, _, e := sceneDecodeAsset(sceneTestZip(t, altered)); e == nil {
		t.Fatal("bad digest accepted")
	}
	frame := sceneTestFrame(7, raw[4:36])
	seq, refs, err := sceneValidateFrame(frame)
	if err != nil || seq != 7 || len(refs) != 1 || refs[0] != id {
		t.Fatal(seq, refs, err)
	}
	for name, mutate := range map[string]func([]byte){"partial clear": func(b []byte) { binary.LittleEndian.PutUint16(b[44:], 600) }, "clip beyond canvas": func(b []byte) { binary.LittleEndian.PutUint16(b[20+66+24:], 161) }, "NaN": func(b []byte) { binary.LittleEndian.PutUint32(b[20+66*2:], math.Float32bits(float32(math.NaN()))) }, "unknown flags": func(b []byte) { b[20+66+3] = 128 }, "invalid sampler": func(b []byte) { b[20+66+9] = 255 }, "missing vertex": func(b []byte) { binary.LittleEndian.PutUint16(b[20+66+64:], 5) }} {
		t.Run(name, func(t *testing.T) {
			b := append([]byte(nil), frame...)
			mutate(b)
			if _, _, e := sceneValidateFrame(b); e == nil {
				t.Fatal("invalid frame accepted")
			}
		})
	}
	for _, value := range []string{"../asset", strings.Repeat("a", 64) + "," + strings.Repeat("a", 64), strings.Repeat("A", 64), strings.Repeat("a", 128*65+1)} {
		if _, e := sceneKnownAssets(value); e == nil {
			t.Fatal("bad cache index accepted")
		}
	}
}

func TestMobileSceneLockedRoomAssetsOnceFullCanvasAndRevocation(t *testing.T) {
	for _, preloaded := range []bool{false, true} {
		t.Run(map[bool]string{false: "host materials", true: "APK materials"}[preloaded], func(t *testing.T) {
			s, m, owner, ticket := mobileTestServer(t)
			login, _ := mobileTestLogin(t, m, 1, "127.0.0.1:9", "Qqt15test")
			token := mobileTestToken(t, login)
			raw, encoded := sceneTestAsset(t)
			httpServer := httptest.NewTLSServer(m)
			defer httpServer.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			url := httpServer.URL + "/v1/watch?room=63&mode=scene"
			if preloaded {
				url += "&have=" + hex.EncodeToString(raw[4:36])
			}
			req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			response, err := httpServer.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != 200 || response.Header.Get("X-QQT-Canvas") != "800x600" || response.Header.Get("X-QQT-Renderer") != "scene-2" {
				t.Fatal(response.StatusCode, response.Header)
			}
			source := s.screenGrants[ticket]
			if m.watching(source, time.Now()) || !m.sceneWatching(source, time.Now()) {
				t.Fatal("scene request activates JPEG")
			}
			if r := s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'Q', nil)); string(r) != "S" {
				t.Fatal(string(r))
			}
			if r := s.spectatorScreenReply("192.0.2.1:9", screenRequest(ticket, 'G', []byte{'A'})); string(r) != "E" {
				t.Fatal("foreign source accepted")
			}
			if sceneTestUpload(t, s, ticket, 'S', 1, sceneTestZip(t, sceneTestFrame(1, raw[4:36])), 19) != 'R' {
				t.Fatal("missing material frame accepted")
			}
			if sceneTestUpload(t, s, ticket, 'A', 2, encoded, 13) != 'S' {
				t.Fatal("chunked asset upload failed")
			}
			if sceneTestUpload(t, s, ticket, 'S', 3, sceneTestZip(t, sceneTestFrame(1, raw[4:36])), 29) != 'S' {
				t.Fatal("scene upload failed")
			}
			read := func() (byte, []byte) {
				var header [5]byte
				if _, e := io.ReadFull(response.Body, header[:]); e != nil {
					t.Fatal(e)
				}
				n := int(binary.BigEndian.Uint32(header[:4]))
				if n < 1 || n > sceneMaxAsset+1 {
					t.Fatal(n)
				}
				data := make([]byte, n-1)
				if _, e := io.ReadFull(response.Body, data); e != nil {
					t.Fatal(e)
				}
				return header[4], data
			}
			kind, metadata := read()
			if kind != 'M' || !bytes.Contains(metadata, []byte(`"uin":2`)) || bytes.Contains(metadata, []byte("private-secret")) {
				t.Fatal("metadata changed", kind)
			}
			assetCount := 0
			for {
				kind, data := read()
				if kind == 'A' {
					assetCount++
					if !bytes.Equal(data, encoded) {
						t.Fatal("material changed")
					}
				}
				if kind == 'S' {
					decoded, e := sceneInflate(data, sceneMaxFrame)
					if e != nil || !bytes.Equal(decoded, sceneTestFrame(1, raw[4:36])) {
						t.Fatal("snapshot changed", e)
					}
					break
				}
				if kind == 'E' {
					t.Fatal(string(data))
				}
			}
			if assetCount != map[bool]int{false: 1, true: 0}[preloaded] {
				t.Fatal("APK cache not used", assetCount)
			}
			time.Sleep(spectatorFrameInterval)
			if sceneTestUpload(t, s, ticket, 'S', 4, sceneTestZip(t, sceneTestFrame(3, raw[4:36])), 58000) != 'S' {
				t.Fatal("skipped snapshot rejected")
			}
			for {
				kind, _ := read()
				if kind == 'A' {
					t.Fatal("material resent on same watch")
				}
				if kind == 'S' {
					break
				}
				if kind == 'E' {
					t.Fatal("stream ended")
				}
			}
			if sceneTestUpload(t, s, ticket, 'S', 5, sceneTestZip(t, sceneTestFrame(2, raw[4:36])), 58000) != 'E' {
				t.Fatal("older frame accepted")
			}
			profile, _ := s.playerStore.Load(t.Context(), 1)
			profile.Identity = 0
			if err = s.playerStore.Save(t.Context(), 1, profile); err != nil {
				t.Fatal(err)
			}
			for {
				kind, data := read()
				if kind == 'E' {
					if !strings.Contains(string(data), "权限") {
						t.Fatal(string(data))
					}
					break
				}
			}
			cancel()
			if owner.moderationKicked.Load() || owner.transportClosed.Load() {
				t.Fatal("mobile login kicked PC")
			}
			state, _ := s.worldState().Room(63)
			if len(state.Snapshot().Members) != 1 {
				t.Fatal("spectator consumed seat")
			}
		})
	}
}
