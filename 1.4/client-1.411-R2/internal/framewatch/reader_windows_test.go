//go:build windows

package framewatch

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestHeaderAllowsOnlyProvenLoaderImageBaseChange(t *testing.T) {
	disk := make([]byte, 1024)
	binary.LittleEndian.PutUint32(disk[172:], 0x10000000)
	sum := sha256.Sum256(disk)
	p := moduleIdentity{HeaderBytes: 1024, HeaderSHA: hex.EncodeToString(sum[:]), ImageBaseOffset: 172, PreferredBase: 0x10000000}
	live := append([]byte(nil), disk...)
	binary.LittleEndian.PutUint32(live[172:], 0x70000000)
	if !loadedHeaderMatches(live, 0x70000000, p) {
		t.Fatal("legitimate relocation rejected")
	}
	if loadedHeaderMatches(live, 0x71000000, p) {
		t.Fatal("wrong loaded base accepted")
	}
	live[200] ^= 1
	if loadedHeaderMatches(live, 0x70000000, p) {
		t.Fatal("unrelated header mutation accepted")
	}
}

func TestAttachRejectsOtherExecutables(t *testing.T) {
	path, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	r, e := Attach(Candidate{windows.GetCurrentProcessId(), path})
	if e == nil {
		r.Close()
		t.Fatal("attached to a non-Client executable")
	}
}

func TestEmbeddedProfilesAreExactAndBounded(t *testing.T) {
	if len(profiles) != 2 {
		t.Fatal("unexpected profile inventory")
	}
	for _, p := range profiles {
		if len(p.Pyd.SHA) != 64 || len(p.Engine.SHA) != 64 || p.FrameOffsets["size"] != 184 {
			t.Fatal("profile shape")
		}
		for _, rva := range p.RVA {
			if rva == 0 || rva+288 > p.Pyd.ImageSize {
				t.Fatal("unbounded profile RVA")
			}
		}
		if p.Engine.SHA != "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68" {
			t.Fatal("unreviewed engine")
		}
	}
}

// An explicitly selected, exact-hash client is required; this test neither
// starts a game nor simulates input. Runtime reports remain outside Git.
func TestNativeCapture(t *testing.T) {
	raw := os.Getenv("QQT_FRAME_WATCH_TEST_PID")
	if raw == "" {
		t.Skip("explicit native target not supplied")
	}
	n, e := strconv.ParseUint(raw, 10, 32)
	if e != nil {
		t.Fatal(e)
	}
	cs, e := Discover()
	if e != nil {
		t.Fatal(e)
	}
	var c Candidate
	for _, x := range cs {
		if x.PID == uint32(n) {
			c = x
		}
	}
	if c.PID == 0 {
		t.Fatal("selected Client.exe was not found")
	}
	dir := os.Getenv("QQT_FRAME_WATCH_TEST_OUTPUT")
	if dir == "" {
		t.Fatal("explicit evidence output not supplied")
	}
	duration := 8 * time.Second
	if v := os.Getenv("QQT_FRAME_WATCH_TEST_SECONDS"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 2 || n > 30 {
			t.Fatal("invalid native test duration")
		}
		duration = time.Duration(n) * time.Second
	}
	result, e := Run(context.Background(), c, dir, duration, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if result.Summary.Samples < 10 || result.Summary.ReadErrors > 10 {
		t.Fatalf("not enough stable evidence: %+v", result.Summary)
	}
	z, e := zip.OpenReader(result.Zip)
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	if len(z.File) != 6 {
		t.Fatal("unexpected report files")
	}
	if e = writeJSON(filepath.Join(dir, "NATIVE-CAPTURE-RESULT.json"), result); e != nil {
		t.Fatal(e)
	}
	// Parsing every sample also catches NaN/Inf coordinates and malformed JSON.
	f, e := os.Open(filepath.Join(result.Directory, "时序样本.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for i := 0; i < result.Summary.Samples; i++ {
		var row any
		if e = dec.Decode(&row); e != nil {
			t.Fatal(e)
		}
	}
}
