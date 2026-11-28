package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	udpReceiveQueuePackets = 4096
	udpReceiveQueueBytes   = 4 << 20
)

type udpReceivedPacket struct {
	data       []byte
	remote     *net.UDPAddr
	length     int
	receivedAt time.Time
}

// These are application queue measurements, not NIC drop counters or wire
// bandwidth. ReceivedDatagrams/ReceivedBytes retain their existing successful-
// enqueue meaning; they are not socket reads or accepted gameplay. Socket
// counters include successful zero-length and oversized reads. Processed counts
// handler returns, including rejection, not authenticated relay success.
// received_bytes includes metadata-only oversized packets. Each stage is counted
// in its own reporting window. A blocked enqueue can finish in a later window;
// compare cumulative reports after joining the reader/consumer, not per-window
// counts. BackpressureMS is recorded when that wait finishes.
type udpIngressReport struct {
	SocketReadDatagrams      uint64  `json:"socket_read_datagrams"`
	SocketReadBytes          uint64  `json:"socket_read_bytes"`
	SocketOversizedDatagrams uint64  `json:"socket_oversized_datagrams"`
	EnqueueAttempts          uint64  `json:"enqueue_attempts"`
	EnqueueCanceledDatagrams uint64  `json:"enqueue_canceled_datagrams"`
	EnqueueCanceledBytes     uint64  `json:"enqueue_canceled_bytes"`
	DequeuedDatagrams        uint64  `json:"dequeued_datagrams"`
	WindowMS                 int64   `json:"window_ms"`
	ReceivedDatagrams        uint64  `json:"received_datagrams"`
	ReceivedBytes            uint64  `json:"received_bytes"`
	Processed                uint64  `json:"processed_datagrams"`
	QueuePackets             int     `json:"queue_packets"`
	QueueBytes               int     `json:"queue_bytes"`
	PeakPackets              int     `json:"peak_queue_packets"`
	PeakBytes                int     `json:"peak_queue_bytes"`
	Backpressure             uint64  `json:"backpressure_events"`
	BackpressureMS           float64 `json:"backpressure_ms"`
	MaxQueueWaitMS           float64 `json:"max_queue_wait_ms"`
	HandlerMS                float64 `json:"handler_ms"`
	MaxHandlerMS             float64 `json:"max_handler_ms"`
	QueueP95UpperMS          float64 `json:"queue_p95_upper_ms"`
	QueueP99UpperMS          float64 `json:"queue_p99_upper_ms"`
	HandlerP95UpperMS        float64 `json:"handler_p95_upper_ms"`
	HandlerP99UpperMS        float64 `json:"handler_p99_upper_ms"`
}

// One receiver and one consumer, with both a byte cap and a packet cap. A full
// queue applies backpressure; it never silently discards an event, ACK, retry,
// or presence registration. Copy only after space is available. The socket
// reader's single 64 KiB buffer is the only unqueued packet storage.
type udpReceiveQueue struct {
	mu               sync.Mutex
	packets          []udpReceivedPacket
	head             int
	count            int
	bytes            int
	byteLimit        int
	ready            chan struct{}
	space            chan struct{}
	start            time.Time
	report           udpIngressReport
	waitHistogram    transportLatencyHistogram
	handlerHistogram transportLatencyHistogram
}

func newUDPReceiveQueue(packetLimit, byteLimit int) *udpReceiveQueue {
	return &udpReceiveQueue{
		packets: make([]udpReceivedPacket, packetLimit), byteLimit: byteLimit,
		ready: make(chan struct{}, 1), space: make(chan struct{}, 1), start: time.Now(),
	}
}

func signalUDPQueue(channel chan struct{}) {
	select {
	case channel <- struct{}{}:
	default:
	}
}

// Account a successful socket read before any enqueue/cancellation outcome.
// It never parses or trusts a wire identity. The additional mutex operation
// is telemetry cost, not a demonstrated performance improvement.
func (queue *udpReceiveQueue) socketRead(length int, oversized bool) {
	queue.mu.Lock()
	queue.report.SocketReadDatagrams++
	queue.report.SocketReadBytes += uint64(length)
	if oversized {
		queue.report.SocketOversizedDatagrams++
	}
	queue.mu.Unlock()
}

func (queue *udpReceiveQueue) canceledEnqueue(packet udpReceivedPacket, blockedAt time.Time, countAttempt bool) {
	queue.mu.Lock()
	if countAttempt {
		queue.report.EnqueueAttempts++
	}
	queue.report.EnqueueCanceledDatagrams++
	queue.report.EnqueueCanceledBytes += uint64(packet.length)
	if !blockedAt.IsZero() {
		queue.report.BackpressureMS += float64(time.Since(blockedAt)) / float64(time.Millisecond)
	}
	queue.mu.Unlock()
}

func (queue *udpReceiveQueue) push(ctx context.Context, packet udpReceivedPacket) bool {
	var blockedAt time.Time
	countAttempt := true
	for {
		if ctx.Err() != nil {
			queue.canceledEnqueue(packet, blockedAt, countAttempt)
			return false
		}
		queue.mu.Lock()
		if countAttempt {
			queue.report.EnqueueAttempts++
			countAttempt = false
		}
		if queue.count < len(queue.packets) && len(packet.data) <= queue.byteLimit-queue.bytes {
			packet.data = append([]byte(nil), packet.data...)
			queue.packets[(queue.head+queue.count)%len(queue.packets)] = packet
			queue.count++
			queue.bytes += len(packet.data)
			queue.report.ReceivedDatagrams++
			queue.report.ReceivedBytes += uint64(packet.length)
			queue.report.PeakPackets = max(queue.report.PeakPackets, queue.count)
			queue.report.PeakBytes = max(queue.report.PeakBytes, queue.bytes)
			if !blockedAt.IsZero() {
				queue.report.BackpressureMS += float64(time.Since(blockedAt)) / float64(time.Millisecond)
			}
			queue.mu.Unlock()
			signalUDPQueue(queue.ready)
			return true
		}
		if blockedAt.IsZero() {
			blockedAt = time.Now()
			queue.report.Backpressure++
		}
		queue.mu.Unlock()
		select {
		case <-ctx.Done():
			queue.canceledEnqueue(packet, blockedAt, false)
			return false
		case <-queue.space:
		}
	}
}

func (queue *udpReceiveQueue) pop() (udpReceivedPacket, bool) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.count == 0 {
		return udpReceivedPacket{}, false
	}
	packet := queue.packets[queue.head]
	queue.packets[queue.head] = udpReceivedPacket{}
	queue.head = (queue.head + 1) % len(queue.packets)
	queue.count--
	queue.bytes -= len(packet.data)
	queue.report.DequeuedDatagrams++
	if queue.count != 0 {
		signalUDPQueue(queue.ready)
	}
	signalUDPQueue(queue.space)
	return packet, true
}

func (queue *udpReceiveQueue) handled(packet udpReceivedPacket, started, finished time.Time) {
	waitMS := float64(started.Sub(packet.receivedAt)) / float64(time.Millisecond)
	handlerMS := float64(finished.Sub(started)) / float64(time.Millisecond)
	queue.mu.Lock()
	queue.report.Processed++
	queue.report.MaxQueueWaitMS = max(queue.report.MaxQueueWaitMS, waitMS)
	queue.report.HandlerMS += handlerMS
	queue.report.MaxHandlerMS = max(queue.report.MaxHandlerMS, handlerMS)
	queue.waitHistogram.add(waitMS)
	queue.handlerHistogram.add(handlerMS)
	queue.mu.Unlock()
}

func (queue *udpReceiveQueue) takeReport(now time.Time) (udpIngressReport, bool) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if now.Sub(queue.start) < 10*time.Second {
		return udpIngressReport{}, false
	}
	report := queue.report
	report.WindowMS = now.Sub(queue.start).Milliseconds()
	report.QueuePackets, report.QueueBytes = queue.count, queue.bytes
	report.QueueP95UpperMS = queue.waitHistogram.upper(95, report.MaxQueueWaitMS)
	report.QueueP99UpperMS = queue.waitHistogram.upper(99, report.MaxQueueWaitMS)
	report.HandlerP95UpperMS = queue.handlerHistogram.upper(95, report.MaxHandlerMS)
	report.HandlerP99UpperMS = queue.handlerHistogram.upper(99, report.MaxHandlerMS)
	queue.waitHistogram, queue.handlerHistogram = transportLatencyHistogram{}, transportLatencyHistogram{}
	queue.start = now
	queue.report = udpIngressReport{PeakPackets: queue.count, PeakBytes: queue.bytes}
	return report, report.SocketReadDatagrams != 0 || report.EnqueueAttempts != 0 || report.DequeuedDatagrams != 0 ||
		report.EnqueueCanceledDatagrams != 0 || report.ReceivedDatagrams != 0 || report.Processed != 0 || report.Backpressure != 0 || queue.count != 0
}

func (server *Server) serveUDP(ctx context.Context, connection *net.UDPConn, config ListenerConfig) {
	defer server.wg.Done()
	if server.config.DisableUDPReceiveQueue {
		server.serveUDPSynchronous(ctx, connection, config)
		return
	}
	queue := newUDPReceiveQueue(udpReceiveQueuePackets, udpReceiveQueueBytes)
	server.serveUDPQueued(ctx, connection, config, queue)
}

func (server *Server) serveUDPQueued(ctx context.Context, connection *net.UDPConn, config ListenerConfig, queue *udpReceiveQueue) {
	ctx, cancel := context.WithCancel(ctx)
	watch := startUDPIngressWatch(ctx, queue, &server.udpRelayWatch)
	if watch != nil {
		defer watch.cancel() // never join a possibly blocked diagnostic writer
	}
	readerDone := make(chan struct{})
	var readerError error
	go func() {
		defer close(readerDone)
		readerError = readUDPIntoQueue(ctx, connection, server.config.MaxPacketSize, queue)
	}()
	defer func() {
		cancel() // also releases a producer waiting on a full queue
		_ = connection.Close()
		<-readerDone // no receiver may outlive this listener's WaitGroup entry
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	local := connection.LocalAddr().String()
	lastRejectionReport := time.Now()
	for {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-server.done:
			return
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-server.done:
			return
		case <-readerDone:
			if readerError != nil {
				server.recordError(fmt.Errorf("UDP read %s: %w", config.Name, readerError))
			}
			return
		case <-ticker.C:
			if watch != nil {
				watch.begin(udpWatchHealth)
			}
			server.reportUDPHealth(local, &lastRejectionReport)
			if watch != nil {
				watch.idle()
			}
			if report, ok := queue.takeReport(time.Now()); ok {
				level := "info"
				if report.Backpressure != 0 {
					level = "warn"
				}
				if watch != nil {
					watch.begin(udpWatchSummaryLog)
				}
				server.log(logEvent{Level: level, Event: "udp_ingress_summary", Network: "udp", LocalAddress: local, UDPIngress: &report})
				if watch != nil {
					watch.idle()
				}
			}
		case <-queue.ready:
			packet, ok := queue.pop()
			if !ok {
				continue
			}
			started := time.Now()
			if watch != nil {
				watch.begin(udpWatchHandler)
			}
			server.handleUDPDatagram(connection, config, local, packet)
			if watch != nil {
				watch.idle()
			}
			queue.handled(packet, started, time.Now())
		}
	}
}

// The reader does not decode, relay, capture, or write log files. Full-size
// reads retain the Windows WSAEMSGSIZE protection even with a small admin cap.
func readUDPIntoQueue(ctx context.Context, connection *net.UDPConn, maxPacketSize int, queue *udpReceiveQueue) error {
	buffer := make([]byte, 64*1024)
	for ctx.Err() == nil {
		if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		n, remote, err := connection.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			return err
		}
		packet := udpReceivedPacket{remote: remote, length: n, receivedAt: time.Now()}
		queue.socketRead(n, n > maxPacketSize)
		if n <= maxPacketSize {
			packet.data = buffer[:n]
		}
		// Oversized input queues only its length/address for rate-limited audit.
		if !queue.push(ctx, packet) {
			return nil
		}
	}
	return nil
}

func (server *Server) serveUDPSynchronous(ctx context.Context, connection *net.UDPConn, config ListenerConfig) {
	watch := startUDPIngressWatch(ctx, nil, &server.udpRelayWatch)
	if watch != nil {
		defer watch.cancel() // no diagnostic join on listener teardown
	}
	buffer := make([]byte, 64*1024)
	local := connection.LocalAddr().String()
	lastHealthReport := time.Now()
	lastRejectionReport := lastHealthReport
	for ctx.Err() == nil {
		if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				server.recordError(err)
			}
			return
		}
		n, remote, err := connection.ReadFromUDP(buffer)
		if time.Since(lastHealthReport) >= time.Second {
			if watch != nil {
				watch.begin(udpWatchHealth)
			}
			server.reportUDPHealth(local, &lastRejectionReport)
			if watch != nil {
				watch.idle()
			}
			lastHealthReport = time.Now()
		}
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			server.recordError(fmt.Errorf("UDP read %s: %w", config.Name, err))
			return
		}
		packet := udpReceivedPacket{remote: remote, length: n, receivedAt: time.Now()}
		if n <= server.config.MaxPacketSize {
			packet.data = append([]byte(nil), buffer[:n]...)
		}
		if watch != nil {
			watch.begin(udpWatchHandler)
		}
		server.handleUDPDatagram(connection, config, local, packet)
		if watch != nil {
			watch.idle()
		}
	}
}

func (server *Server) reportUDPHealth(local string, lastRejectionReport *time.Time) {
	if time.Since(*lastRejectionReport) >= 10*time.Second {
		server.flushRoomPeerUDPRejections()
		server.flushQQT1UDPRecovery(time.Now())
		server.flushRoomPeerBandwidth(time.Now())
		server.flushRoomPeerInputObservation(time.Now())
		*lastRejectionReport = time.Now()
	}
	if skipped := server.roomPeerPartialTargets.Swap(0); skipped != 0 {
		server.log(logEvent{Level: "warn", Event: "room_peer_udp_partial_targets_summary", Result: fmt.Sprintf("skipped_target_copies_%d", skipped), Network: "udp", LocalAddress: local})
	}
	if summary, ok := server.requestLimitSummary(); ok {
		server.log(logEvent{Level: "warn", Event: "request_limit_summary", Result: summary, Network: "udp", LocalAddress: local})
	}
}

func (server *Server) handleUDPDatagram(connection *net.UDPConn, config ListenerConfig, local string, packet udpReceivedPacket) {
	id := fmt.Sprintf("udp-%08d", server.connection.Add(1))
	remote, data, n := packet.remote, packet.data, packet.length
	if server.ipBanActive(remote.String(), time.Now()) {
		return
	}
	// Per-endpoint UDP budget: one abusive source (or a spoofed rotation)
	// cannot consume another player's allowance, and a shared NAT address is
	// never implicated for one member. Authenticated players keep their
	// existing per-account gameplay budget downstream.
	if !server.allowUDPSource(remote, time.Now()) {
		return
	}
	if n > server.config.MaxPacketSize {
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectOversizedDatagram, logEvent{Level: "warn", Event: "datagram_rejected", ConnectionID: id, MessageLength: n, Result: "over_limit", Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
		return
	}
	if !roomPeerMulticastDatagram(data) && !game.IsUDPRecovery(data) && !game.IsPeerTransport(data) {
		server.capturePacket(id, "client_to_server", "udp", local, remote.String(), data)
		server.log(logEvent{Level: "debug", Event: "message_received", ConnectionID: id, MessageLength: n, Result: "observed", Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
	}
	if server.handleLegacyUDPControl(connection, config.Name, id, local, remote, data) {
		return
	}
	response, result := config.response, "preset"
	if config.Response.EchoAfterReceive {
		response, result = data, "echo"
	}
	if len(response) > 0 && server.takeResponse(config) {
		if _, err := connection.WriteToUDP(response, remote); err != nil {
			server.log(logEvent{Level: "error", Event: "udp_write_failed", ConnectionID: id, ErrorContext: err.Error()})
			return
		}
		server.capturePacket(id, "server_to_client", "udp", local, remote.String(), response)
		server.log(logEvent{Level: "debug", Event: "message_sent", ConnectionID: id, MessageLength: len(response), Result: result, Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
	}
}
