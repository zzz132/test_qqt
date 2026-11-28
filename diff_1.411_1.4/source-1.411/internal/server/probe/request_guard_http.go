package probe

// UDP source budgets and HTTP source budgets. Neither layer trusts a wire
// identity: the UDP key is the observed ip:port only (never a claimed player
// number), and HTTP never reads X-Forwarded-For/X-Real-IP. A shared NAT address
// is therefore never penalised for one noisy member.

import (
	"net"
	"net/http"
	"time"
)

const (
	// Malformed or unauthorised datagrams cost more than a valid gameplay
	// packet, so a garbage flood drains its own source budget faster without
	// lowering the rate a legitimate 256 FPS client needs.
	udpInvalidSourceCost = 8
)

// allowUDPSource charges one datagram to its observed endpoint. Endpoints are
// budgeted individually, so one abusive source cannot exhaust another player's
// allowance even when both sit behind the same NAT address. A separate global
// bucket is the last-resort bound against many rotating sources.
func (server *Server) allowUDPSource(remote *net.UDPAddr, now time.Time) bool {
	if remote == nil {
		return false
	}
	guard := server.requestGuard()
	// Source admission first: a source that already exceeded its own allowance
	// must not keep draining the aggregate bucket that serves every player.
	if !guard.udpSources.allow(remote.String(), now, 1) {
		server.logRequestLimitRejection(requestLimitClassUDPSource, "udp_source_datagram_budget")
		return false
	}
	if !guard.udpTotal.allow("udp-total", now, 1) {
		server.logRequestLimitRejection(requestLimitClassUDPTotal, "udp_total_datagram_budget")
		return false
	}
	return true
}

// chargeUDPInvalidSource adds the extra cost of a datagram that failed cheap
// structural validation. The result is intentionally ignored: the datagram was
// already dropped, this only shortens the source's remaining allowance.
func (server *Server) chargeUDPInvalidSource(remote *net.UDPAddr, now time.Time) {
	if remote == nil {
		return
	}
	server.requestGuard().udpSources.allow(remote.String(), now, udpInvalidSourceCost)
}

// httpSourceKey uses the accepted connection's remote address only. Forwarded
// headers are client-controlled and are never consulted for a budget or a ban.
func httpSourceKey(request *http.Request) string {
	if request == nil {
		return ""
	}
	return remoteHost(request.RemoteAddr)
}

// requestLimitHTTP bounds per-source HTTP work before any decode, database
// access or password derivation. It is applied to the GM/administrative
// listener and the public resource listener.
func (server *Server) requestLimitHTTP(next http.Handler) http.Handler {
	if next == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !server.requestGuard().httpSources.allow(httpSourceKey(request), time.Now(), 1) {
			server.logRequestLimitRejection(requestLimitClassHTTPRequests, "http_source_request_rate")
			writer.Header().Set("Retry-After", "1")
			writer.Header().Set("Cache-Control", "no-store")
			http.Error(writer, "请求过于频繁，请稍后再试", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(writer, request)
	})
}

// requestLimitHTTPHandler returns the wrapped handler once so listener startup
// does not allocate a new closure per request.
func (server *Server) requestLimitHTTPHandler(next http.Handler) http.Handler {
	return server.requestLimitHTTP(next)
}
