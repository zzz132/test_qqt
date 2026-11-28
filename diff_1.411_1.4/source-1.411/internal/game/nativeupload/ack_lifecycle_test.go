package nativeupload

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

func completeAckFixture(t *testing.T) (*fixture, Ack, Ack) {
	t.Helper()
	f := newFixture(t, 8)
	durable, err := f.a.Handle(t.Context(), f.scope, f.chunk(t, 0))
	if err != nil || durable.Status != Durable {
		t.Fatal(durable, err)
	}
	complete, err := f.a.Handle(t.Context(), f.scope, f.finish(t))
	if err != nil || complete.Status != ArchiveReceived {
		t.Fatal(complete, err)
	}
	return f, durable, complete
}

func TestEncodeAckChecksExactExpiryWithoutHandle(t *testing.T) {
	f, durable, complete := completeAckFixture(t)
	var calls atomic.Int32
	f.a.mac = func(d Direction, h, b []byte) ([32]byte, error) {
		calls.Add(1)
		return testMAC(d, h, b)
	}
	f.now.Add(int64(10*time.Minute - time.Nanosecond))
	history, err := f.a.EncodeAck(complete)
	if err != nil {
		t.Fatal("active boundary", err)
	}
	if _, err = f.a.EncodeAck(complete); err != nil || calls.Load() != 2 {
		t.Fatal("active same ACK retry", err, calls.Load())
	}
	f.now.Add(1)
	for _, ack := range []Ack{complete, durable, {Status: Pending, Digest: f.decl.Digest}, {Status: Retry}} {
		if wire, err := f.a.EncodeAck(ack); wire != nil || !errors.Is(err, ErrClosed) {
			t.Fatal("expired ACK returned bytes", ack, wire, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("signed after observed expiry", calls.Load())
	}
	if _, err = Decode(history, f.scope, ServerToClient, testMAC); err != nil {
		t.Fatal("old historical receipt changed", err)
	}
	before, count := f.pool.Usage()
	r, err := f.a.ExportRecovery(io.Discard)
	after, afterCount := f.pool.Usage()
	if err != nil || !errors.Is(r.FirstError, ErrClosed) || r.DurablePrefix != 1 || before != after || count != afterCount {
		t.Fatal("lost cause/prefix/ownership", r, err, before, after)
	}
}

func TestEncodeAckCloseAndExpiryDuringRealMACComputation(t *testing.T) {
	for _, action := range []string{"close", "expiry", "reentrant-close-export"} {
		t.Run(action, func(t *testing.T) {
			f, _, complete := completeAckFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			f.a.mac = func(d Direction, h, b []byte) ([32]byte, error) {
				if action == "reentrant-close-export" {
					f.a.Close(ErrConflict)
					if _, err := f.a.ExportRecovery(io.Discard); err != nil {
						return [32]byte{}, err
					}
				} else {
					close(entered)
					<-release
				}
				return testMAC(d, h, b)
			}
			type outcome struct {
				wire []byte
				err  error
			}
			done := make(chan outcome, 1)
			go func() { wire, err := f.a.EncodeAck(complete); done <- outcome{wire, err} }()
			want := ErrConflict
			if action != "reentrant-close-export" {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("signer not entered")
				}
				if action == "close" {
					f.a.Close(ErrConflict)
				} else {
					f.now.Add(int64(10 * time.Minute))
					want = ErrClosed
				}
				close(release)
			}
			select {
			case got := <-done:
				if got.wire != nil || !errors.Is(got.err, want) {
					t.Fatal("new positive receipt escaped", got, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("callback reentry/close deadlocked")
			}
			f.now.Add(int64(10 * time.Minute))
			r, err := f.a.ExportRecovery(io.Discard)
			if err != nil || !errors.Is(r.FirstError, want) || r.DurablePrefix != 1 {
				t.Fatal("first cause changed", r, err, want)
			}
		})
	}
}
