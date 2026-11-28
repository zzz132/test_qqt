package probe

import (
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	tcpSendMaxPackets = 256
	tcpSendMaxBytes   = 1 << 20
	tcpSendTimeout    = 10 * time.Second
)

type tcpSendRequest struct {
	data     []byte
	result   string
	accepted time.Time
	complete chan bool
	current  func() bool
}

// One writer owns a connection. Queue accounting includes the active write;
// producers never wait for queue space or another player's network.
type tcpSender struct {
	server            *Server
	connection        net.Conn
	session           *connectionSession
	id, local, remote string
	maxPackets        int
	maxBytes          int
	timeout           time.Duration
	mu                sync.Mutex
	queue             []*tcpSendRequest
	active            *tcpSendRequest
	packets, bytes    int
	closed, finishing bool
	wake              chan struct{}
	done              chan struct{}
	exited            chan struct{}
}

// Caller holds liveMu, also used by shutdown's sender scan. No writer can be
// added to wg after that scan has stopped new registrations and sends.
func (server *Server) tcpSenderLocked(connection net.Conn, id, local, remote string) *tcpSender {
	if connection == nil {
		return nil
	}
	select {
	case <-server.done:
		return nil
	default:
	}
	if sender := server.tcpSenders[connection]; sender != nil {
		return sender
	}
	session := server.liveSessions[connection]
	// Production sockets must stay registered until departure completes. This
	// prevents a stale broadcast snapshot from reviving an unregistered socket.
	if server.done != nil && session == nil {
		return nil
	}
	if session != nil && session.transportClosed.Load() {
		return nil
	}
	sender := &tcpSender{
		server: server, connection: connection, session: session,
		id: id, local: local, remote: remote,
		maxPackets: tcpSendMaxPackets, maxBytes: tcpSendMaxBytes, timeout: tcpSendTimeout,
		wake: make(chan struct{}, 1), done: make(chan struct{}), exited: make(chan struct{}),
	}
	if server.tcpSenders == nil {
		server.tcpSenders = make(map[net.Conn]*tcpSender)
	}
	server.tcpSenders[connection] = sender
	server.wg.Add(1)
	go func() {
		defer server.wg.Done()
		defer close(sender.exited)
		sender.run()
	}()
	return sender
}

func (server *Server) tcpSenderFor(connection net.Conn, id, local, remote string) *tcpSender {
	server.liveMu.Lock()
	sender := server.tcpSenderLocked(connection, id, local, remote)
	server.liveMu.Unlock()
	return sender
}

// enqueueTCP reports queue acceptance, not delivery. Cross-player effects use
// this API; request acknowledgements use writeTCP outside shared executors.
func (server *Server) enqueueTCP(connection net.Conn, id, local, remote string, data []byte, result string) bool {
	return server.enqueueTCPIfCurrent(connection, id, local, remote, data, result, nil)
}

func (server *Server) enqueueTCPIfCurrent(connection net.Conn, id, local, remote string, data []byte, result string, current func() bool) bool {
	sender := server.tcpSenderFor(connection, id, local, remote)
	return sender != nil && sender.enqueueIfCurrent(data, result, nil, current)
}

func (server *Server) writeTCP(connection net.Conn, id, local, remote string, data []byte, result string) bool {
	return server.writeTCPIfCurrent(connection, id, local, remote, data, result, nil)
}

func (server *Server) writeTCPIfCurrent(connection net.Conn, id, local, remote string, data []byte, result string, current func() bool) bool {
	sender := server.tcpSenderFor(connection, id, local, remote)
	if sender == nil {
		return false
	}
	complete := make(chan bool, 1)
	if !sender.enqueueIfCurrent(data, result, complete, current) {
		return false
	}
	return <-complete
}

func (sender *tcpSender) enqueue(data []byte, result string, complete chan bool) bool {
	return sender.enqueueIfCurrent(data, result, complete, nil)
}

// current is checked by the single writer after earlier packets have drained.
// It must inspect only concurrent-safe state and never wait for the sender or
// a session lock. Superseded notifications are successful no-ops, not transport
// failures; the connection and following packets remain usable.
func (sender *tcpSender) enqueueIfCurrent(data []byte, result string, complete chan bool, current func() bool) bool {
	now := time.Now()
	sender.mu.Lock()
	if sender.closed || sender.finishing {
		sender.mu.Unlock()
		return false
	}
	reason := ""
	if sender.packets >= sender.maxPackets || len(data) > sender.maxBytes-sender.bytes {
		reason = "queue_limit"
	} else if oldest := sender.oldestLocked(); oldest != nil && !now.Before(oldest.accepted.Add(sender.timeout)) {
		reason = "packet_expired"
	}
	if reason != "" {
		event := sender.stopLocked(reason, result, "outbound queue cannot accept another packet", now)
		sender.mu.Unlock()
		sender.finishStop(event)
		return false
	}
	request := &tcpSendRequest{data: append([]byte(nil), data...), result: result, accepted: now, complete: complete, current: current}
	sender.queue = append(sender.queue, request)
	sender.packets++
	sender.bytes += len(request.data)
	// Every other notification can alter the native cache (login, purchases,
	// GM/activity grants, expiry, room transitions). Conservatively invalidate
	// the page window rather than maintaining a second list of all emitters.
	// Inventory ACKs/receipts themselves carry no independent item changes.
	if sender.session != nil && !strings.HasPrefix(result, "inventory_page_") {
		sender.session.inventoryOutboundVersion.Add(1)
	}
	sender.mu.Unlock()
	select {
	case sender.wake <- struct{}{}:
	default:
	}
	return true
}

func (sender *tcpSender) oldestLocked() *tcpSendRequest {
	if sender.active != nil {
		return sender.active
	}
	if len(sender.queue) != 0 {
		return sender.queue[0]
	}
	return nil
}

func (sender *tcpSender) run() {
	for {
		sender.mu.Lock()
		if sender.closed {
			sender.mu.Unlock()
			return
		}
		if len(sender.queue) == 0 {
			if sender.finishing {
				event := sender.stopLocked("", "", "", time.Now())
				sender.mu.Unlock()
				sender.finishStop(event)
				return
			}
			sender.mu.Unlock()
			select {
			case <-sender.wake:
			case <-sender.done:
				return
			case <-sender.server.done:
				sender.stop("", "", "")
				return
			}
			continue
		}
		request := sender.queue[0]
		sender.queue[0] = nil
		sender.queue = sender.queue[1:]
		sender.active = request
		sender.mu.Unlock()
		if request.current != nil && !request.current() {
			if !sender.completeRequest(request) {
				return
			}
			continue
		}
		deadline := request.accepted.Add(sender.timeout)
		if !time.Now().Before(deadline) {
			sender.stop("packet_expired", request.result, "packet exceeded its queue and write deadline")
			return
		}
		if err := sender.connection.SetWriteDeadline(deadline); err != nil {
			sender.stop("set_write_deadline_failed", request.result, err.Error())
			return
		}
		remaining := request.data
		if strings.Contains(request.result, "game_over") {
			sender.server.log(logEvent{Level: "info", Event: "game_over_send_started", ConnectionID: sender.id, Result: fmt.Sprintf("queue_ms_%d_bytes_%d", time.Since(request.accepted).Milliseconds(), len(request.data))})
		}
		for len(remaining) > 0 {
			n, err := sender.connection.Write(remaining)
			if strings.HasPrefix(request.result, "qqt_chat") {
				delta := transportLaneReport{}
				if n > 0 && n <= len(remaining) {
					delta.OutputWrites, delta.OutputBytes = 1, uint64(n)
				}
				if err != nil || n <= 0 || n > len(remaining) {
					delta.WriteErrors = 1
				}
				sender.server.transportTraffic.record(time.Now(), trafficChatTCP, delta)
			}
			if err == nil && (n <= 0 || n > len(remaining)) {
				err = io.ErrShortWrite
			}
			if err != nil {
				sender.stop("tcp_write_failed", request.result, err.Error())
				return
			}
			remaining = remaining[n:]
		}
		sender.server.capturePacket(sender.id, "server_to_client", "tcp", sender.local, sender.remote, request.data)
		level := "debug"
		if strings.HasPrefix(request.result, "qqt_adventure_game_begin") || strings.HasPrefix(request.result, "qqt_adventure_create_pve_npc_boss") {
			level = "info"
		}
		if bit := initialLobbyReplyBit(request.result); bit != 0 && sender.session != nil && sender.session.lobbyDiagnosticBits.Or(bit)&bit == 0 {
			level = "info"
		}
		sender.server.log(logEvent{Level: level, Event: "message_sent", ConnectionID: sender.id, MessageLength: len(request.data), Result: request.result, Network: "tcp", LocalAddress: sender.local, RemoteAddress: sender.remote})
		if !sender.completeRequest(request) {
			return
		}
	}
}

func (sender *tcpSender) completeRequest(request *tcpSendRequest) bool {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if sender.closed {
		return false
	}
	sender.active = nil
	sender.packets--
	sender.bytes -= len(request.data)
	if request.complete != nil {
		request.complete <- true
	}
	return true
}

// Stop never takes a session or room mutex. Closing the socket wakes its read
// loop, which remains the sole owner of account/room departure cleanup.
func (sender *tcpSender) stop(reason, result, detail string) {
	sender.mu.Lock()
	event := sender.stopLocked(reason, result, detail, time.Now())
	sender.mu.Unlock()
	sender.finishStop(event)
}

func (sender *tcpSender) stopLocked(reason, result, detail string, now time.Time) *logEvent {
	if sender.closed {
		return nil
	}
	sender.closed = true
	if sender.session != nil {
		sender.session.closeTransport()
	}
	event := &logEvent{Level: "warn", Event: "tcp_send_connection_failed", ConnectionID: sender.id, Result: result,
		ErrorContext: reason + ": " + detail, Network: "tcp", LocalAddress: sender.local, RemoteAddress: sender.remote,
		QueuePackets: sender.packets, QueueBytes: sender.bytes}
	if oldest := sender.oldestLocked(); oldest != nil {
		event.OldestPacketMS = now.Sub(oldest.accepted).Milliseconds()
	}
	if sender.session != nil {
		event.AccountID = fmt.Sprint(sender.session.boundUIN.Load())
		event.RoomID = fmt.Sprint(sender.session.liveRoomID.Load())
	}
	if sender.active != nil && sender.active.complete != nil {
		sender.active.complete <- false
	}
	for _, request := range sender.queue {
		if request.complete != nil {
			request.complete <- false
		}
	}
	sender.active = nil
	sender.queue = nil
	sender.packets, sender.bytes = 0, 0
	close(sender.done)
	if reason == "" {
		event.Event = ""
	}
	return event
}

func (sender *tcpSender) finishStop(event *logEvent) {
	if event == nil {
		return
	}
	_ = sender.connection.Close()
	if event.Event != "" {
		sender.server.log(*event)
	}
}

// Cancels a queued district admission immediately, before departure waits for
// session/room locks. A revoked continuation must not remain waiting for the
// very admission that is trying to retire it.
func (session *connectionSession) closeTransport() (alreadyClosed bool) {
	session.shopLifecycleMu.Lock()
	defer session.shopLifecycleMu.Unlock()
	if security := session.adventureSecurity.Load(); security != nil {
		security.shopGate.Lock()
		defer security.shopGate.Unlock()
	}
	alreadyClosed = session.transportClosed.Swap(true)
	if !alreadyClosed && session.transportDone != nil {
		close(session.transportDone)
	}
	return alreadyClosed
}

func (server *Server) stopTCP(connection net.Conn) {
	server.liveMu.Lock()
	sender := server.tcpSenders[connection]
	session := server.liveSessions[connection]
	alreadyClosed := false
	if session != nil {
		alreadyClosed = session.closeTransport()
	}
	server.liveMu.Unlock()
	if sender != nil {
		sender.stop("", "", "")
	} else if connection != nil && !alreadyClosed {
		_ = connection.Close()
	}
}

// Moderator notices must reach the wire before EOF. Drain only this player's
// bounded queue; its writer enforces the same deadlines while callers return.
func (server *Server) closeTCPAfterFlush(connection net.Conn) {
	server.liveMu.RLock()
	sender := server.tcpSenders[connection]
	server.liveMu.RUnlock()
	if sender == nil {
		server.stopTCP(connection)
		return
	}
	sender.mu.Lock()
	sender.finishing = true
	if sender.session != nil {
		sender.session.closeTransport()
	}
	sender.mu.Unlock()
	select {
	case sender.wake <- struct{}{}:
	default:
	}
}
