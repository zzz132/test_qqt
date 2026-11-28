package probe

// Bounded HTTP listener admission. http.Server's ReadHeaderTimeout bounds time
// but not how many accepted sockets (and therefore handler goroutines) can be
// in flight, so a slow-header flood would still grow without limit. The
// limiter caps concurrent accepted connections per listener and returns the
// slot on Close; excess sockets are closed immediately instead of being served.

import (
	"net"
	"sync"
	"sync/atomic"
)

const (
	requestGuardDefaultGMHTTPConnections      = 64
	requestGuardDefaultContentHTTPConnections = 128
	requestGuardDefaultMobileHTTPConnections  = 64
)

type limitedHTTPListener struct {
	inner     net.Listener
	slots     chan struct{}
	closeOnce sync.Once
	rejected  atomic.Uint64
	log       func(result string)
}

type limitedHTTPConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func (conn *limitedHTTPConn) Close() error {
	err := conn.Conn.Close()
	conn.once.Do(conn.release)
	return err
}

// limitHTTPListener wraps a listener with a hard concurrent-connection cap. A
// nil inner listener, or a capacity of zero or less, disables the layer.
func limitHTTPListener(inner net.Listener, capacity int, logger func(result string)) net.Listener {
	if inner == nil || capacity <= 0 {
		return inner
	}
	return &limitedHTTPListener{inner: inner, slots: make(chan struct{}, capacity), log: logger}
}

func (listener *limitedHTTPListener) Accept() (net.Conn, error) {
	for {
		conn, err := listener.inner.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case listener.slots <- struct{}{}:
			return &limitedHTTPConn{Conn: conn, release: func() { <-listener.slots }}, nil
		default:
			_ = conn.Close()
			listener.rejected.Add(1)
			// logRequestLimitRejection already aggregates to one line per
			// interval, so a slow-header flood cannot grow the log.
			if listener.log != nil {
				listener.log("http_listener_connection_limit")
			}
		}
	}
}

func (listener *limitedHTTPListener) Close() error {
	var err error
	listener.closeOnce.Do(func() { err = listener.inner.Close() })
	return err
}

func (listener *limitedHTTPListener) Addr() net.Addr { return listener.inner.Addr() }

func (server *Server) httpListenerCapacity(kind int) int {
	guards := server.config.RequestGuards
	switch kind {
	case httpListenerGM:
		return resolveRequestGuardValue(guards.GMHTTPMaxConnections, requestGuardDefaultGMHTTPConnections)
	case httpListenerContent:
		return resolveRequestGuardValue(guards.ContentHTTPMaxConnections, requestGuardDefaultContentHTTPConnections)
	default:
		return resolveRequestGuardValue(guards.MobileSpectatorMaxConnections, requestGuardDefaultMobileHTTPConnections)
	}
}

const (
	httpListenerGM = iota
	httpListenerContent
	httpListenerMobile
)

// limitedHTTPListenerFor wraps a listener using the configured cap and reports
// rejections through the aggregated request-limit diagnostic.
func (server *Server) limitedHTTPListenerFor(inner net.Listener, kind int) net.Listener {
	return limitHTTPListener(inner, server.httpListenerCapacity(kind), func(string) {
		server.logRequestLimitRejection(requestLimitClassHTTPConnections, "http_listener_connection_limit")
	})
}
