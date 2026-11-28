package clientlongsession

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestExplicitActualPPPFixtureMatchesPinOrFailsClosedWithoutLoadingDLL(t *testing.T) {
	path := os.Getenv("QQT_MONITOR_PPP_FIXTURE")
	if path == "" {
		t.Skip("optional explicit read-only PPP fixture not supplied")
	}
	signature, status := pinnedSignature(path)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(b)
	actual := hex.EncodeToString(digest[:])
	if actual == PPPHash {
		if status != "pinned" || len(signature) != 24 {
			t.Fatalf("pinned actual PPP not recognized: %s", status)
		}
	} else if status != "unsupported_module_hash" || signature != nil {
		t.Fatal("unknown actual PPP was treated as a supported native layout")
	}
	t.Logf("explicit DLL bytes=%d sha256=%s binding=%s; file parsed only, not loaded", len(b), actual, status)
}

type syntheticMemory struct {
	Address, Base  uintptr
	Data           []byte
	Reads, Queries int
}

func newSynthetic() *syntheticMemory {
	f := &syntheticMemory{Address: 0x20000, Base: 0x10000000, Data: make([]byte, 0x30000)}
	f.put(0, uint32(f.Base+0xd214))
	f.put(4, uint32(f.Base+0xd1ec))
	for i := 0; i < 8; i++ {
		p := peerBase + i*peerStride
		f.put(p, uint32(f.Base+0xd4f0))
		f.put(p+0x460, 5)
		f.put(p+0x464, uint32(1000+i))
		f.put(p+0x468, uint32(i+1))
		f.put(p+pendingOffset, uint32(i))
	}
	return f
}
func (f *syntheticMemory) put(offset int, value uint32) {
	binary.LittleEndian.PutUint32(f.Data[offset:], value)
}
func (f *syntheticMemory) Read(at uintptr, n int) ([]byte, bool) {
	f.Reads++
	if at < f.Address || at-f.Address+uintptr(n) > uintptr(len(f.Data)) {
		return nil, false
	}
	return append([]byte(nil), f.Data[at-f.Address:at-f.Address+uintptr(n)]...), true
}
func (f *syntheticMemory) Region(at uintptr) (memoryRegion, bool) {
	f.Queries++
	if at >= f.Address+uintptr(len(f.Data)) {
		return memoryRegion{}, false
	}
	return memoryRegion{f.Address, uintptr(len(f.Data)), true}, true
}

func TestPinnedCounterValidationAndNoIdentityExport(t *testing.T) {
	for _, address := range []uintptr{0x20000, 0x90000000} {
		f := newSynthetic()
		f.Address = address
		p := peerCounters(f.Read, f.Address, f.Base)
		if len(p) != 8 || p[7].Pending == nil || *p[7].Pending != 7 || !*p[7].Active {
			t.Fatal("counter fixture invalid")
		}
		b, _ := json.Marshal(p)
		if strings.Contains(string(b), "uin") || strings.Contains(string(b), "player_id") {
			t.Fatal("identity exported")
		}
	}
	for _, offset := range []int{0, 4, peerBase, peerBase + peerStride} {
		f := newSynthetic()
		f.put(offset, 1)
		if peerCounters(f.Read, f.Address, f.Base) != nil {
			t.Fatal("invalid object interpreted as send queue")
		}
	}
}

func TestNativeUnstableAndOutOfRangeAreUnknown(t *testing.T) {
	f := newSynthetic()
	f.put(peerBase+pendingOffset, 4097)
	p := peerCounters(f.Read, f.Address, f.Base)
	if p[0].Pending != nil || p[0].Status != "invalid_count" {
		t.Fatal("invalid count emitted as real")
	}
	f.put(peerBase+pendingOffset, 4096)
	p = peerCounters(f.Read, f.Address, f.Base)
	if p[0].Pending == nil || *p[0].Pending != 4096 {
		t.Fatal("boundary rejected")
	}
	reads := 0
	read := func(at uintptr, n int) ([]byte, bool) {
		b, ok := f.Read(at, n)
		if at == f.Address+peerBase+0x460 {
			reads++
			if reads == 2 {
				return make([]byte, 12), true
			}
		}
		return b, ok
	}
	p = peerCounters(read, f.Address, f.Base)
	if p[0].Pending != nil || p[0].Status != "unstable_or_unreadable" {
		t.Fatal("room transition emitted stale count")
	}
}

func TestScanBudgetContinuationAndExpiredDeadline(t *testing.T) {
	f := newSynthetic()
	now := time.Unix(1, 0)
	found, _, count := scanController(f, f.Base, f.Address, now.Add(time.Second), func() time.Time { return now })
	if found != f.Address || count > scanByteBudget {
		t.Fatal("valid controller or byte budget")
	}
	f = newSynthetic()
	f.Data = make([]byte, scanByteBudget*2)
	found, cursor, count := scanController(f, f.Base, f.Address, now.Add(time.Second), func() time.Time { return now })
	if found != 0 || count != scanByteBudget || cursor != f.Address+scanByteBudget {
		t.Fatal("scan did not stop and preserve cursor")
	}
	f = newSynthetic()
	_, _, count = scanController(f, f.Base, f.Address, now, func() time.Time { return now })
	if count != 0 || f.Reads != 0 || f.Queries != 0 {
		t.Fatal("work performed after deadline")
	}
	if nativeTimeBudget > 10*time.Millisecond || nativePeriod < 30*time.Second {
		t.Fatal("native sampling budget relaxed")
	}
	if ReadAccess != 0x410 || ReadAccess&(0x1|0x2|0x8|0x20|0x800) != 0 {
		t.Fatal("process mutation rights requested")
	}
}

func TestMultipleNativeScansShareOneByteAllowance(t *testing.T) {
	now := time.Unix(1, 0)
	f := newSynthetic()
	f.Data = make([]byte, scanByteBudget*2)
	_, _, a := scanControllerWithBudget(f, f.Base, f.Address, now.Add(time.Second), func() time.Time { return now }, 150<<10)
	_, _, b := scanControllerWithBudget(f, f.Base, f.Address, now.Add(time.Second), func() time.Time { return now }, scanByteBudget-a)
	before := f.Reads
	_, _, c := scanControllerWithBudget(f, f.Base, f.Address, now.Add(time.Second), func() time.Time { return now }, scanByteBudget-a-b)
	if a+b != scanByteBudget || c != 0 || f.Reads != before {
		t.Fatal("per-process scans exceeded shared allowance")
	}
}
