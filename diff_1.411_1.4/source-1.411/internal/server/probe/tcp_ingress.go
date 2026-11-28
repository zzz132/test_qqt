package probe

import (
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"
)

// The OS keepalive timer checks the original socket without injecting a game
// packet. Some Windows versions only support enabling their default probes.
func enableTCPIdleProbe(connection net.Conn) error {
	tcp, ok := connection.(*net.TCPConn)
	if !ok {
		return fmt.Errorf("idle probe requires a TCP socket")
	}
	err := tcp.SetKeepAliveConfig(net.KeepAliveConfig{
		Enable: true, Idle: time.Minute, Interval: 30 * time.Second, Count: 10,
	})
	if err == nil {
		return nil
	}
	if fallbackErr := tcp.SetKeepAlive(true); fallbackErr != nil {
		return errors.Join(err, fallbackErr)
	}
	return nil
}

const (
	tcpIngressDefaultMaxConnections = 4096
	tcpIngressDefaultFrameTimeout   = 10 * time.Second
)

// Slots cover all game/shop TCP listeners in this server, including handlers
// still finishing departure. Rejected connections never allocate a session,
// packet buffer or handler goroutine. No account or shared-IP ban is implied.
type tcpIngressState struct {
	active      atomic.Int64
	rejected    atomic.Uint64
	lastLogNS   atomic.Int64
	diagnostics qqt4TCPIngressDiagnostics
}

func (state *tcpIngressState) acquire(limit int) bool {
	for {
		active := state.active.Load()
		if active >= int64(limit) {
			return false
		}
		if state.active.CompareAndSwap(active, active+1) {
			return true
		}
	}
}

func (state *tcpIngressState) release() {
	state.active.Add(-1)
}

// Keep an exact cumulative rejection count, but emit at most one diagnostic
// per second. A burst of refused sockets must not create one log per socket.
func (state *tcpIngressState) reject(now time.Time) (uint64, bool) {
	total := state.rejected.Add(1)
	nowNS := now.UnixNano()
	last := state.lastLogNS.Load()
	if last != 0 && nowNS-last < int64(time.Second) {
		return total, false
	}
	return total, state.lastLogNS.CompareAndSwap(last, nowNS)
}

func (config Config) tcpMaxConnections() int {
	if config.MaxTCPConnections == 0 {
		return tcpIngressDefaultMaxConnections
	}
	return config.MaxTCPConnections
}

func (config Config) tcpFrameTimeout() time.Duration {
	if config.TCPFrameTimeoutMS == 0 {
		return tcpIngressDefaultFrameTimeout
	}
	return time.Duration(config.TCPFrameTimeoutMS) * time.Millisecond
}

func (config Config) validateTCPIngressSettings() error {
	if config.MaxTCPConnections < 0 || config.MaxTCPConnections > 65536 {
		return fmt.Errorf("max_tcp_connections must be 0 (default) or between 1 and 65536")
	}
	if config.TCPFrameTimeoutMS != 0 && (config.TCPFrameTimeoutMS < 100 || config.TCPFrameTimeoutMS > 300000) {
		return fmt.Errorf("tcp_frame_timeout_ms must be 0 (default) or between 100 and 300000")
	}
	return nil
}

// Idle time still applies between complete packets. Once a first/partial
// frame is in progress, new bytes cannot extend its absolute completion time.
// Only the read deadline changes; the existing sender owns write deadlines.
func tcpFrameReadDeadline(now, started time.Time, idle, frameTimeout time.Duration) time.Time {
	deadline := now.Add(idle)
	if !started.IsZero() {
		if frameDeadline := started.Add(frameTimeout); frameDeadline.Before(deadline) {
			deadline = frameDeadline
		}
	}
	return deadline
}
