package clientlongsession

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"time"
)

// Exact definitions shared with scripts/diagnose-client-sync.py. A different
// build or unstable object is unavailable, never a guessed count.
const PPPHash = "62daf8340b35d30946714960cddfde3e12c51c2e5ab873667539c62e13c3005a"
const peerBase = 0x88
const peerStride = 0x4b28
const pendingOffset = 0x448c
const maxPending = 4096
const scanByteBudget = 256 << 10
const nativePeriod = 30 * time.Second
const nativeTimeBudget = 10 * time.Millisecond

type PeerCounter struct {
	Slot    int     `json:"slot"`
	Active  *bool   `json:"active"`
	Pending *uint32 `json:"pending_send_records"`
	Status  string  `json:"status"`
}
type NativeSample struct {
	Status          string        `json:"status"`
	PPPHash         string        `json:"ppp_sha256,omitempty"`
	RetryComparison string        `json:"retry_comparison,omitempty"`
	Peers           []PeerCounter `json:"peers"`
	ScanBytes       int           `json:"scan_bytes"`
	ObserverMS      float64       `json:"observer_ms"`
	BudgetOverrun   bool          `json:"budget_overrun"`
}
type memoryRegion struct {
	Address, Size uintptr
	Readable      bool
}
type memoryReader interface {
	Read(uintptr, int) ([]byte, bool)
	Region(uintptr) (memoryRegion, bool)
}
type nativeState struct {
	base, controller, cursor uintptr
	hash, retry              string
	signature                []byte
}

func word(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
func validController(read func(uintptr, int) ([]byte, bool), controller, base uintptr) bool {
	if controller < 0x10000 || controller >= 0xfffd0000 || base > 0xffff0000 {
		return false
	}
	for _, test := range [][2]uintptr{{0, 0xd214}, {4, 0xd1ec}, {peerBase, 0xd4f0}, {peerBase + peerStride, 0xd4f0}} {
		b, ok := read(controller+test[0], 4)
		if !ok || len(b) != 4 || word(b) != uint32(base+test[1]) {
			return false
		}
	}
	return true
}

func peerCounters(read func(uintptr, int) ([]byte, bool), controller, base uintptr) []PeerCounter {
	if !validController(read, controller, base) {
		return nil
	}
	out := make([]PeerCounter, 0, 8)
	for i := 0; i < 8; i++ {
		p := controller + peerBase + uintptr(i)*peerStride
		a, aok := read(p+0x460, 12)
		c, cok := read(p+pendingOffset, 4)
		b, bok := read(p+0x460, 12)
		v, vok := read(p, 4)
		entry := PeerCounter{Slot: i, Status: "unstable_or_unreadable"}
		if aok && bok && cok && vok && len(a) == 12 && len(c) == 4 && len(v) == 4 && bytes.Equal(a, b) && word(v) == uint32(base+0xd4f0) {
			// UIN and player ID are used only for the boolean validity test;
			// neither raw identifier is retained in any log or summary.
			player := binary.LittleEndian.Uint16(a[8:10])
			active := word(a[4:8]) != 0 && player != 0 && player != 0xffff
			entry.Active = &active
			count := word(c)
			entry.Status = "invalid_count"
			if count <= maxPending {
				entry.Pending = &count
				entry.Status = "sampled"
			}
		}
		out = append(out, entry)
	}
	if !validController(read, controller, base) {
		return nil
	}
	return out
}

// Every query/read/candidate validation checks a shared monotonic deadline.
// An individual Windows API call cannot be preempted; actual overruns are
// recorded instead of falsely claiming a hard real-time OS guarantee.
func scanController(mem memoryReader, base, start uintptr, deadline time.Time, now func() time.Time) (uintptr, uintptr, int) {
	return scanControllerWithBudget(mem, base, start, deadline, now, scanByteBudget)
}

func scanControllerWithBudget(mem memoryReader, base, start uintptr, deadline time.Time, now func() time.Time, byteBudget int) (uintptr, uintptr, int) {
	if byteBudget < 0 {
		byteBudget = 0
	}
	if byteBudget > scanByteBudget {
		byteBudget = scanByteBudget
	}
	if start < 0x10000 || start >= 0xfffd0000 {
		start = 0x10000
	}
	cursor, scanned, queries := start, 0, 0
	pattern := make([]byte, 4)
	binary.LittleEndian.PutUint32(pattern, uint32(base+0xd214))
	read := func(at uintptr, n int) ([]byte, bool) {
		if !now().Before(deadline) {
			return nil, false
		}
		return mem.Read(at, n)
	}
	for cursor < 0xfffd0000 && scanned < byteBudget && queries < 4096 && now().Before(deadline) {
		region, ok := mem.Region(cursor)
		queries++
		if !ok || region.Size == 0 || region.Address+region.Size <= cursor {
			return 0, 0x10000, scanned
		}
		end := region.Address + region.Size
		if cursor < region.Address {
			cursor = region.Address
		}
		if end > 0xfffd0000 {
			end = 0xfffd0000
		}
		if !region.Readable {
			cursor = end
			continue
		}
		for cursor < end && scanned < byteBudget && now().Before(deadline) {
			n := int(end - cursor)
			if n > 64<<10 {
				n = 64 << 10
			}
			if n > byteBudget-scanned {
				n = byteBudget - scanned
			}
			block, ok := read(cursor, n)
			scanned += n
			if ok {
				for offset := 0; offset+4 <= len(block) && now().Before(deadline); {
					pos := bytes.Index(block[offset:], pattern)
					if pos < 0 {
						break
					}
					at := cursor + uintptr(offset+pos)
					if at%4 == 0 && validController(read, at, base) {
						return at, cursor + uintptr(n), scanned
					}
					offset += pos + 1
				}
			}
			cursor += uintptr(n)
		}
	}
	if cursor >= 0xfffd0000 {
		cursor = 0x10000
	}
	return 0, cursor, scanned
}

func pinnedSignature(path string) ([]byte, string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "module_unreadable"
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if err != nil || len(b) > 16<<20 {
		return nil, "module_size_unavailable"
	}
	digest := sha256.Sum256(b)
	if hex.EncodeToString(digest[:]) != PPPHash {
		return nil, "unsupported_module_hash"
	}
	p, err := pe.NewFile(bytes.NewReader(b))
	if err != nil {
		return nil, "module_pe_invalid"
	}
	defer p.Close()
	for _, s := range p.Sections {
		const rva = 0x5407
		const n = 24
		span := s.VirtualSize
		if s.Size < span {
			span = s.Size
		}
		if s.VirtualAddress <= rva && rva+n <= s.VirtualAddress+span {
			at := int(s.Offset + rva - s.VirtualAddress)
			if at >= 0 && at+n <= len(b) {
				return append([]byte(nil), b[at:at+n]...), "pinned"
			}
		}
	}
	return nil, "module_signature_missing"
}
