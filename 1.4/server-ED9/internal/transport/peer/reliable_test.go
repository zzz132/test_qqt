package peer

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
	"time"
)

func testStream() Stream {
	return Stream{Identity: [16]byte{1}, UIN: 1000001, Player: 1, Room: 7, Game: 77, Epoch: 42}
}

func TestPeerReliableIndependentAuditAndCommitFailure(t *testing.T) {
	s := testStream()
	q, _ := NewOutbox(s)
	r, _ := NewReceiver(s)
	now := time.Unix(1, 0)
	in, err := q.Enqueue([]byte("bomb/explosion/coin"), now)
	if err != nil || !q.PeerReceipt(s, in.Instance) {
		t.Fatal(in, err)
	}
	if q.CommitReceipt(s, 1) {
		t.Fatal("unsent audit acknowledged")
	}
	if attempts, err := q.Poll(now); err != nil || len(attempts) != 1 {
		t.Fatal(attempts, err)
	}
	failed := errors.New("business transaction rolled back")
	high, err := r.Receive(in, func(Input) error { return failed })
	if high != 0 || !errors.Is(err, failed) || r.SettlementBarrier(1) == nil {
		t.Fatal(high, err)
	}
	if n, _, _, _ := q.Status(); n != 1 {
		t.Fatal("peer ACK retired server input")
	}
	commits := 0
	high, err = r.Receive(in, func(Input) error { commits++; return nil })
	if high != 1 || err != nil {
		t.Fatal(high, err)
	}
	for range 3 {
		if h, e := r.Receive(in, func(Input) error { commits++; return nil }); h != 1 || e != nil {
			t.Fatal(h, e)
		}
	}
	if commits != 1 || !q.CommitReceipt(s, high) || r.SettlementBarrier(1) != nil {
		t.Fatal("non-idempotent or gap", commits)
	}
	if n, b, a, e := q.Status(); n != 0 || b != 0 || a != 1 || e != nil {
		t.Fatal(n, b, a, e)
	}
}

func TestPeerReliableAmbiguousCommitNeedsPersistedIdempotence(t *testing.T) {
	s := testStream()
	r, _ := NewReceiver(s)
	in := Input{Stream: s, Instance: 1, Payload: []byte("critical receipt")}
	// A fixture durable ledger shared across receiver recreation. Transport
	// itself cannot know whether a timed-out business transaction committed.
	ledger := make(map[uint64][]byte)
	applications := 0
	commit := func(in Input) error {
		if old, exists := ledger[in.Instance]; exists {
			if !bytes.Equal(old, in.Payload) {
				return ErrConflict
			}
			return nil
		}
		ledger[in.Instance] = bytes.Clone(in.Payload)
		applications++
		return errors.New("commit succeeded but its response was lost")
	}
	if high, err := r.Receive(in, commit); high != 0 || err == nil {
		t.Fatal("ambiguous commit ACKed", high, err)
	}
	if high, err := r.Receive(in, commit); high != 1 || err != nil {
		t.Fatal(high, err)
	}
	fresh, _ := NewReceiver(s)
	if high, err := fresh.Receive(in, commit); high != 1 || err != nil || applications != 1 {
		t.Fatal("business idempotence lost across receiver restart", high, err, applications)
	}
}

func TestPeerReliableReorderingConflictsAndNativeRetransmissions(t *testing.T) {
	s := testStream()
	q, _ := NewOutbox(s)
	r, _ := NewReceiver(s)
	now := time.Unix(1, 0)
	first, _ := q.Enqueue([]byte("same native packet"), now)
	second, _ := q.Enqueue(first.Payload, now) // actual native retry must still pass
	if second.Instance == first.Instance {
		t.Fatal("native retry collapsed")
	}
	var applied []uint64
	apply := func(in Input) error { applied = append(applied, in.Instance); return nil }
	if high, err := r.Receive(second, apply); high != 0 || err != nil {
		t.Fatal(high, err)
	}
	changed := cloneInput(second)
	changed.Payload[0] ^= 1
	if _, err := r.Receive(changed, apply); !errors.Is(err, ErrConflict) {
		t.Fatal("pending conflict", err)
	}
	if high, err := r.Receive(first, apply); high != 2 || err != nil {
		t.Fatal(high, err)
	}
	for _, in := range []Input{second, first, second} {
		if high, err := r.Receive(in, apply); high != 2 || err != nil {
			t.Fatal(high, err)
		}
	}
	if len(applied) != 2 || applied[0] != 1 || applied[1] != 2 {
		t.Fatal("cross-path duplicate or native retry suppressed", applied)
	}
	if _, err := r.Receive(changed, apply); !errors.Is(err, ErrConflict) {
		t.Fatal("committed conflict", err)
	}
	for field := range 7 {
		wrong := cloneInput(first)
		switch field {
		case 0:
			wrong.Stream.Identity[0]++
		case 1:
			wrong.Stream.UIN++
		case 2:
			wrong.Stream.Player++
		case 3:
			wrong.Stream.Room++
		case 4:
			wrong.Stream.Game++
		case 5:
			wrong.Stream.Epoch++
		case 6:
			wrong.Instance = 0
		}
		if _, err := r.Receive(wrong, apply); !errors.Is(err, ErrBinding) {
			t.Fatal(field, err)
		}
	}
}

func TestPeerReliableBoundsAndExplicitRecovery(t *testing.T) {
	s := testStream()
	q, _ := NewOutbox(s)
	r, _ := NewReceiver(s)
	now := time.Unix(1, 0)
	for range Window {
		if _, err := q.Enqueue(make([]byte, MaxPayload), now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.Enqueue([]byte{1}, now); !errors.Is(err, ErrWindow) {
		t.Fatal(err)
	}
	if n, b, _, _ := q.Status(); n != Window || b != MaxBytes {
		t.Fatal(n, b)
	}
	if err := q.Recover(s, 0, now); err != nil {
		t.Fatal(err)
	}
	if attempts, err := q.Poll(now); len(attempts) != 8 || err != nil {
		t.Fatal(len(attempts), err)
	}
	if attempts, err := q.Poll(now.Add(MaxAge)); len(attempts) != 0 || !errors.Is(err, ErrExpired) {
		t.Fatal(len(attempts), err)
	}
	if n, b, _, _ := q.Status(); n != Window || b != MaxBytes {
		t.Fatal("failure silently dropped events", n, b)
	}
	wrong := s
	wrong.Epoch++
	if err := q.Recover(wrong, 0, now); !errors.Is(err, ErrBinding) {
		t.Fatal(err)
	}
	if high, err := r.Receive(Input{s, Window + 1, []byte{1}}, func(Input) error { return nil }); high != 0 || !errors.Is(err, ErrWindow) {
		t.Fatal(high, err)
	}
	if _, n, b := r.Status(); n != 0 || b != 0 {
		t.Fatal("far-ahead input allocated", n, b)
	}
}

type networkEvent struct {
	at    time.Time
	audit bool
	in    Input
	ack   uint64
}

// Virtual-time network: two independently lossy legs, jitter-induced reorder,
// cross-path duplicates and a 500ms burst stall. These are transport events,
// not claims about complete original game snapshot restoration.
func TestPeerReliableLossDelayAndIndependentACKMatrix(t *testing.T) {
	for _, loss := range []int{1, 3, 5, 10} {
		for _, latency := range []int{80, 150, 300} {
			t.Run(fmt.Sprintf("loss%d-delay%d", loss, latency), func(t *testing.T) {
				s := testStream()
				q, _ := NewOutbox(s)
				r, _ := NewReceiver(s)
				rng := rand.New(rand.NewPCG(uint64(loss), uint64(latency)))
				start := time.Unix(100, 0)
				now := start
				var events []networkEvent
				committed := make([]int, 49)
				next := 1
				attempts, lostInputs, lostACKs := 0, 0, 0
				for step := 0; step < 1400; step++ {
					now = start.Add(time.Duration(step) * 10 * time.Millisecond)
					if next <= 48 && step%3 == 0 {
						in, err := q.Enqueue([]byte{byte(next), 1, 2, 3, 4}, now)
						if err != nil {
							t.Fatal(err)
						}
						q.PeerReceipt(s, in.Instance) // peer may receive while audit copy is lost
						next++
					}
					out, err := q.Poll(now)
					if err != nil {
						t.Fatal(step, err)
					}
					for _, in := range out {
						attempts++
						// Force the first server copy missing even though the peer ACK exists.
						if attempts == 1 || rng.IntN(100) < loss {
							lostInputs++
							continue
						}
						delay := time.Duration(latency+rng.IntN(100)) * time.Millisecond
						if step >= 20 && step < 40 {
							delay += 500 * time.Millisecond
						}
						events = append(events, networkEvent{at: now.Add(delay), audit: true, in: in})
						if in.Instance%5 == 0 {
							events = append(events, networkEvent{at: now.Add(delay + 20*time.Millisecond), audit: true, in: in})
						}
					}
					remaining := events[:0]
					var generated []networkEvent
					for _, ev := range events {
						if ev.at.After(now) {
							remaining = append(remaining, ev)
							continue
						}
						if ev.audit {
							high, err := r.Receive(ev.in, func(in Input) error { committed[in.Instance]++; return nil })
							if err != nil {
								t.Fatal(err)
							}
							if lostACKs == 0 || rng.IntN(100) < loss {
								lostACKs++
								continue
							}
							generated = append(generated, networkEvent{at: now.Add(time.Duration(latency+rng.IntN(100)) * time.Millisecond), ack: high})
						} else {
							q.CommitReceipt(s, ev.ack)
						} // stale reordered cumulative ACK is harmless
					}
					events = append(remaining, generated...)
					if n, _, high, _ := q.Status(); next == 49 && n == 0 && high == 48 {
						break
					}
				}
				if n, _, high, err := q.Status(); n != 0 || high != 48 || err != nil {
					t.Fatal(n, high, err)
				}
				for i := 1; i <= 48; i++ {
					if committed[i] != 1 {
						t.Fatal("critical event application count", i, committed[i])
					}
				}
				if r.SettlementBarrier(48) != nil || lostInputs == 0 || lostACKs == 0 {
					t.Fatal("missing independent loss or settlement gate")
				}
				t.Logf("48 inputs committed once, audit attempts=%d lost-inputs=%d lost-ACKs=%d finish=%s", attempts, lostInputs, lostACKs, now.Sub(start))
			})
		}
	}
}

func TestPeerReliableSimulated4008001200Sessions(t *testing.T) {
	for _, sessions := range []int{400, 800, 1200} {
		t.Run(fmt.Sprint(sessions), func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			for i := range sessions {
				s := testStream()
				s.UIN += uint32(i)
				s.Identity[1], s.Identity[2] = byte(i), byte(i>>8)
				q, _ := NewOutbox(s)
				r, _ := NewReceiver(s)
				in, err := q.Enqueue(bytes.Repeat([]byte{byte(i)}, 112), start)
				if err != nil {
					t.Fatal(err)
				}
				q.Poll(start)
				high, err := r.Receive(in, func(Input) error { return nil })
				if err != nil || !q.CommitReceipt(s, high) {
					t.Fatal(err)
				}
			}
			runtime.ReadMemStats(&after)
			t.Logf("simulated sequential sessions=%d elapsed=%s allocated-bytes=%d; excludes socket/NAT/game CPU and live residency", sessions, time.Since(start), after.TotalAlloc-before.TotalAlloc)
		})
	}
}

func TestPeerReliableConcurrentCommitAndRetainedMemoryBounds(t *testing.T) {
	for _, sessions := range []int{400, 800, 1200} {
		t.Run(fmt.Sprint(sessions), func(t *testing.T) {
			type pair struct {
				sender   *Outbox
				receiver *Receiver
			}
			runtime.GC()
			var before, resident runtime.MemStats
			runtime.ReadMemStats(&before)
			pairs := make([]pair, sessions)
			start := time.Now()
			for i := range sessions {
				s := testStream()
				s.UIN += uint32(i)
				s.Identity[1], s.Identity[2] = byte(i), byte(i>>8)
				q, _ := NewOutbox(s)
				r, _ := NewReceiver(s)
				for range 8 {
					if _, err := q.Enqueue(bytes.Repeat([]byte{byte(i)}, 112), start); err != nil {
						t.Fatal(err)
					}
				}
				pairs[i] = pair{q, r}
			}
			runtime.ReadMemStats(&resident)
			var wg sync.WaitGroup
			for worker := range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := worker; i < sessions; i += 8 {
						p := pairs[i]
						out, err := p.sender.Poll(start)
						if err != nil {
							t.Error(err)
							return
						}
						commits := 0
						var same sync.WaitGroup
						for range 2 {
							same.Add(1)
							go func() {
								defer same.Done()
								for _, in := range out {
									high, err := p.receiver.Receive(in, func(Input) error { commits++; return nil })
									if err != nil {
										t.Error(err)
										return
									}
									p.sender.CommitReceipt(in.Stream, high)
								}
							}()
						}
						same.Wait()
						if commits != 8 {
							t.Errorf("session %d committed %d times", i, commits)
						}
						if n, b, h, e := p.sender.Status(); n != 0 || b != 0 || h != 8 || e != nil {
							t.Error(n, b, h, e)
						}
					}
				}()
			}
			wg.Wait()
			t.Logf("simulated resident sessions=%d 8 outstanding inputs each; allocated=%d heap-live-delta=%d wall=%s; excludes network/game/public capacity", sessions, resident.TotalAlloc-before.TotalAlloc, int64(resident.HeapAlloc)-int64(before.HeapAlloc), time.Since(start))
			runtime.KeepAlive(pairs)
		})
	}
}
