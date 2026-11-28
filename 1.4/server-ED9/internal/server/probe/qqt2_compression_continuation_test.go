package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// A hall TCP continuation must not leave one receiver dependent on its retired
// TCP owner. Exercise the real ownership transfer with an in-memory auth
// registry and no player store, dispatcher, scene callback or sanction task.
func TestQQT2CompressionDistrictContinuationMatrix(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		for _, mixed := range []bool{false, true} {
			t.Run(fmt.Sprintf("players_%d_mixed_%t", count, mixed), func(t *testing.T) {
				m := qqt2NewCompressionMatrix(t, count, mixed)
				server := m.f.server
				if server.playerStore != nil {
					t.Fatal("continuation fixture must not open a database")
				}
				// Model an already authenticated login, including the production
				// security registry. Do not rely on its nil-registry test bypass.
				server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
				for _, p := range m.f.players {
					security := p.adventureSecurity.Load()
					security.attached = 1
					security.expires = time.Now().Add(time.Minute)
					server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(p.remoteAddress), UIN: p.UIN}] = security
				}
				m.round(t, 1, 77, "before_continuation")
				for round := 0; round < 2; round++ {
					for index, old := range m.f.players {
						sequence, err := json.Marshal(server.roomPeerUDPSequences)
						if err != nil {
							t.Fatal(err)
						}
						security := old.adventureSecurity.Load()
						connection, client := net.Pipe()
						t.Cleanup(func() { connection.Close(); client.Close() })
						go io.Copy(io.Discard, client)
						replacement := &connectionSession{}
						if !server.registerLiveSession(replacement, connection, "compression-continuation",
							"127.0.0.1:18000", fmt.Sprintf("127.0.0.1:%d", 45000+round*count+index)) {
							t.Fatal("register continuation")
						}
						if err := server.bindSessionContinuation(replacement, old.UIN); err != nil {
							t.Fatal(err)
						}
						if !server.promoteSessionContinuation(old, "compression-matrix") {
							t.Fatal("promote continuation")
						}
						// The production departure wrapper defers this detach even
						// when promotion returns early; unregister alone does not.
						server.detachAdventureSecurity(old)
						server.unregisterLiveSession(old.connection)
						m.f.players[index] = replacement
						if old.liveUIN.Load() != 0 || replacement.adventureSecurity.Load() != security || security.attached != 1 {
							t.Fatal("TCP ownership or login-wide security did not transfer exactly once")
						}
						after, err := json.Marshal(server.roomPeerUDPSequences)
						if err != nil || !bytes.Equal(sequence, after) {
							t.Fatal("TCP continuation changed the native sequence namespace")
						}
						endpoint := server.roomPeerUDPPresence[replacement.UIN]
						if endpoint.Session != replacement || endpoint.Address.String() != m.f.sockets[index].LocalAddr().String() {
							t.Fatal("TCP continuation lost the existing UDP registration")
						}
						context, wasCapable := m.contexts[index]
						delete(m.contexts, index)
						m.round(t, uint32(10+round*count+index), 77, "continued_owner_raw")
						if wasCapable {
							// An old challenge cannot promote its old owner. The next
							// HELLO keeps the decoder nonce and increments its login-
							// wide counter, as the native periodic renewal does.
							compressionTestConfirm(t, m.f, index, m.acks[index])
							m.round(t, uint32(40+round*count+index), 77, "stale_confirm_raw")
							// Retired entries are pruned at most once per second.
							// A native renewal waits at least 3/10 seconds; respect
							// the smaller server guard instead of weakening it for
							// an unrealistically immediate test-only HELLO.
							if cap := server.roomPeerCompression.caps[replacement.UIN]; cap != nil {
								if delay := time.Until(cap.touched.Add(time.Second + 10*time.Millisecond)); delay > 0 {
									time.Sleep(delay)
								}
							}
							context.Counter++
							m.acks[index] = compressionTestHello(t, m.f, index, context)
							m.contexts[index] = context
							if capability := server.roomPeerCompression.caps[replacement.UIN]; capability == nil || capability.owner != replacement {
								t.Fatal("renewal retained the retired TCP owner")
							}
						}
						m.round(t, uint32(70+round*count+index), 77, "continued_owner_renewed")
					}
				}
				var wireBytes uint64
				for _, d := range m.deliveries {
					wireBytes += uint64(len(d.Wire) / 2)
				}
				stats := server.roomPeerBandwidth.totals
				if stats.Datagrams != uint64(len(m.deliveries)) || stats.PayloadBytes != wireBytes {
					t.Fatal("continued connection wire totals do not match counters")
				}
				t.Logf("players=%d mixed=%t tcp_continuations=%d actual_udp_copies=%d", count, mixed, count*2, len(m.deliveries))
			})
		}
	}
}
