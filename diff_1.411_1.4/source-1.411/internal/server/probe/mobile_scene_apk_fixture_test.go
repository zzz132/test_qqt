package probe

// Explicit loopback-only fixture using captured original-GFX drawing data.
// It creates synthetic accounts in t.TempDir, never a player's database.
import (
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMobileSceneAPKFixture(t *testing.T) {
	path, gfx := os.Getenv("QQT_MOBILE_SCENE_FIXTURE"), os.Getenv("QQT_MOBILE_SCENE_GFX")
	if path == "" || gfx == "" {
		t.Skip("explicit paired scene fixture only")
	}
	s, m, _, ticket := mobileTestServer(t)
	cert, err := tls.LoadX509KeyPair(filepath.Join(path, "mobile-cert.pem"), filepath.Join(path, "mobile-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:18444")
	if err != nil {
		t.Fatal(err)
	}
	h := &http.Server{Handler: m}
	defer h.Close()
	defer m.close()
	go h.Serve(tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}))
	assets, err := filepath.Glob(filepath.Join(gfx, "scene-assets", "*.z"))
	if err != nil || len(assets) == 0 {
		t.Fatal("no captured assets")
	}
	var frames [][]byte
	for n := 1; n <= 3; n++ {
		frame, err := os.ReadFile(filepath.Join(gfx, fmt.Sprintf("scene-%04d.raw", n)))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = sceneValidateFrame(frame); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
	fmt.Println("SCENE fixture ready: loopback:18444, synthetic UIN 1/password Qqt15test, full locked room 63; no real game session")
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(spectatorFrameInterval)
	defer ticker.Stop()
	var sequence, transfer uint32
	materialsSent := false
	for {
		select {
		case <-timer.C:
			return
		case <-ticker.C:
			if _, err = os.Stat(filepath.Join(path, "fixture-stop")); err == nil {
				return
			}
			demand := s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'Q', nil))
			if string(demand) != "S" && string(demand) != "B" {
				continue
			}
			if !materialsSent {
				for _, asset := range assets {
					encoded, err := os.ReadFile(asset)
					if err != nil {
						t.Fatal(err)
					}
					transfer++
					if reply := sceneTestUpload(t, s, ticket, 'A', transfer, encoded, 58000); reply != 'S' && reply != 'B' {
						t.Fatalf("asset reply %c", reply)
					}
				}
				materialsSent = true
			}
			sequence++
			raw := append([]byte(nil), frames[int(sequence-1)%len(frames)]...)
			binary.LittleEndian.PutUint32(raw[4:], sequence)
			names := []byte("1,200,190,cde6bcd232")
			roster := []byte("1,2,cde6bcd232")
			binary.LittleEndian.PutUint16(raw[14:], uint16(len(names)))
			binary.LittleEndian.PutUint16(raw[16:], uint16(len(roster)))
			raw = append(raw, names...)
			raw = append(raw, roster...)
			transfer++
			reply := sceneTestUpload(t, s, ticket, 'S', transfer, sceneTestZip(t, raw), 58000)
			if reply != 'S' && reply != 'B' && reply != 'I' {
				t.Fatalf("frame reply %c", reply)
			}
		}
	}
}
