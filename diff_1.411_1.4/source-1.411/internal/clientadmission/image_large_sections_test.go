package clientadmission

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
)

// Sparse synthetic file contents, not an allocated or installed large image.
// The real production parser and every detector read through this ReaderAt.
type b15Patch struct {
	at int64
	b  []byte
}
type b15Sparse struct {
	size, readBytes, furthest int64
	maxRead, calls            int
	patches                   []b15Patch
	failAt                    int64
	failure                   error
	ctx                       context.Context
	cancel                    context.CancelFunc
}

func (r *b15Sparse) ReadAt(b []byte, at int64) (int, error) {
	r.calls++
	r.maxRead = max(r.maxRead, len(b))
	if at < 0 || at > r.size || int64(len(b)) > r.size-at {
		return 0, io.EOF
	}
	if r.failAt >= 0 && at+int64(len(b)) > r.failAt {
		if r.cancel != nil {
			r.cancel()
		}
		if r.failure != nil {
			return 0, r.failure
		}
	}
	if r.ctx != nil {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
	}
	clear(b)
	for _, p := range r.patches {
		lo, hi := max(at, p.at), min(at+int64(len(b)), p.at+int64(len(p.b)))
		if lo < hi {
			copy(b[lo-at:hi-at], p.b[lo-p.at:hi-p.at])
		}
	}
	r.readBytes += int64(len(b))
	r.furthest = max(r.furthest, at+int64(len(b)))
	return len(b), nil
}

func b15Image(sizes []uint32, alias bool) *b15Sparse {
	h := fixtureImage(false, 0x600)
	binary.LittleEndian.PutUint16(h[0x86:], uint16(len(sizes)))
	binary.LittleEndian.PutUint32(h[0x98+32:], 0x1000)
	binary.LittleEndian.PutUint32(h[0x98+36:], 0x200)
	raw, rva := uint32(0x200), uint32(0x1000)
	end := int64(0x600)
	for i, n := range sizes {
		at := 0x178 + i*40
		clear(h[at : at+40])
		copy(h[at:], fmt.Sprintf(".text%d", i))
		binary.LittleEndian.PutUint32(h[at+8:], n)
		binary.LittleEndian.PutUint32(h[at+12:], rva)
		binary.LittleEndian.PutUint32(h[at+16:], n)
		binary.LittleEndian.PutUint32(h[at+20:], raw)
		binary.LittleEndian.PutUint32(h[at+36:], 0x60000020)
		end = max(end, int64(raw)+int64(n))
		if !alias {
			raw += n
		}
		rva = (rva + n + 0xfff) &^ 0xfff
	}
	binary.LittleEndian.PutUint32(h[0x98+56:], rva)
	return &b15Sparse{size: end, patches: []b15Patch{{0, h}}, failAt: -1}
}

func (r *b15Sparse) runtimeAt(at int64) {
	entry := make([]byte, 0x2a)
	copy(entry, staticEntry)
	entry[0x25] = 0x68
	binary.LittleEndian.PutUint32(entry[0x26:], 0x401200)
	head := make([]byte, 40)
	binary.LittleEndian.PutUint32(head, 3)
	binary.LittleEndian.PutUint32(head[32:], 1)
	binary.LittleEndian.PutUint32(head[36:], 0x401240)
	array, info := make([]byte, 4), make([]byte, 4)
	binary.LittleEndian.PutUint32(array, 0x401280)
	binary.LittleEndian.PutUint32(info, 0x1312d65)
	r.patches = append(r.patches, b15Patch{at, entry}, b15Patch{0x400, head}, b15Patch{0x440, array}, b15Patch{0x480, info})
}

func TestLargeExecutableSectionsCompleteOrdinaryImages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sizes []uint32
	}{
		{"exact_old_128MiB", []uint32{128 << 20}},
		{"old_limit_plus_file_alignment", []uint32{(128 << 20) + 512}},
		{"single_160MiB", []uint32{160 << 20}},
		{"two_disjoint_80MiB_sections", []uint32{80 << 20, 80 << 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := b15Image(tc.sizes, false)
			got, err := RecognizeImage(r, r.size)
			t.Logf("file=%d read=%d furthest=%d maxRead=%d calls=%d reason=%q error=%v", r.size, r.readBytes, r.furthest, r.maxRead, r.calls, got, err)
			if err != nil || got != "" || r.furthest != r.size || r.maxRead > 65536 {
				t.Fatalf("complete ordinary executable was not fully inspected: %q %v", got, err)
			}
		})
	}
}

func TestLargeExecutableSectionsFindRealStructureAfterOldLimit(t *testing.T) {
	const stride = int64(65536 - 64)
	for _, at := range []int64{0x200 + (128 << 20) + 32768, 0x200 + (((128<<20)/stride)+1)*stride - 8} {
		t.Run(fmt.Sprintf("offset_%d", at), func(t *testing.T) {
			r := b15Image([]uint32{160 << 20}, false)
			r.runtimeAt(at)
			got, err := RecognizeImage(r, r.size)
			t.Logf("marker=%d read=%d furthest=%d maxRead=%d reason=%q error=%v", at, r.readBytes, r.furthest, r.maxRead, got, err)
			if err != nil || got != "epl_static_structure" {
				t.Fatalf("late actual metadata signature was skipped: %q %v", got, err)
			}
		})
	}
}

func TestLargeExecutableSectionsLateFailureAndCancellationStayIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"access_denied", syscall.Errno(5)},
		{"truncated_read", io.ErrUnexpectedEOF},
		{"cancelled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := b15Image([]uint32{160 << 20}, false)
			r.failAt = 0x200 + (129 << 20)
			if tc.cause == context.Canceled {
				r.ctx, r.cancel = context.WithCancel(context.Background())
				defer r.cancel()
			} else {
				r.failure = tc.cause
			}
			got, err := RecognizeImage(r, r.size)
			var detail *ImageInspectionError
			t.Logf("failedAfter=%d actualRead=%d reason=%q error=%v", r.failAt, r.readBytes, got, err)
			if got != "" || !errors.Is(err, tc.cause) || !errors.As(err, &detail) || detail.Stage != "static" {
				t.Fatalf("late failure was swallowed or replaced: %q %v %+v", got, err, detail)
			}
		})
	}
}

func TestLargeExecutableSectionsRawAliasCannotAmplifyBudget(t *testing.T) {
	r := b15Image([]uint32{1 << 20, 1 << 20, 1 << 20}, true)
	got, err := RecognizeImage(r, r.size)
	t.Logf("file=%d actualRead=%d maxRead=%d calls=%d reason=%q error=%v", r.size, r.readBytes, r.maxRead, r.calls, got, err)
	if got != "" || err == nil || err.Error() != "PE executable section scan limit" || r.readBytes > r.size+4096 || r.maxRead > 65536 {
		t.Fatalf("raw alias amplified scan work: %q %v bytes=%d file=%d", got, err, r.readBytes, r.size)
	}
}

func TestLargeExecutableSectionsDoNotJoinSectionBoundaries(t *testing.T) {
	r := b15Image([]uint32{4096, 4096}, false)
	at := int64(0x200 + 4096 - 8)
	r.runtimeAt(at)
	if got, err := RecognizeImage(r, r.size); err != nil || got != "" {
		t.Fatalf("two separate sections fabricated a contiguous code signature: %q %v", got, err)
	}
}

func TestLargeExecutableSectionsMalformedBoundsStillRejected(t *testing.T) {
	for _, tc := range []string{"raw_eof", "rva_overlap", "rva_overflow"} {
		t.Run(tc, func(t *testing.T) {
			r := b15Image([]uint32{80 << 20, 80 << 20}, false)
			h := r.patches[0].b
			switch tc {
			case "raw_eof":
				r.size--
			case "rva_overlap":
				binary.LittleEndian.PutUint32(h[0x178+40+12:], 0x2000)
			case "rva_overflow":
				binary.LittleEndian.PutUint32(h[0x178+40+12:], 0xfffffff0)
			}
			if got, err := RecognizeImage(r, r.size); err == nil || got != "" {
				t.Fatalf("malformed executable became a clean result: %q %v", got, err)
			}
		})
	}
}
