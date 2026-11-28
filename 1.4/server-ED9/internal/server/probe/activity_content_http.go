package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
)

// The resource listener exposes only immutable GET/HEAD content. In particular
// it does not change GM's loopback binding or expose its administrative routes.
func (s *Server) startActivityContentHTTP(ctx context.Context) error {
	if s.config.ActivityContentHTTPAddress == "" || s.gmHandler == nil {
		return nil
	}
	listener, err := net.Listen("tcp", s.config.ActivityContentHTTPAddress)
	if err != nil {
		return err
	}
	h := activityContentOnlyHandler(s.gmHandler)
	server := &http.Server{Handler: s.requestLimitHTTP(h), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	s.closers = append(s.closers, server)
	s.addresses = append(s.addresses, BoundAddress{Name: "activity-content-http", Network: "http", Address: listener.Addr().String()})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := server.Serve(s.limitedHTTPListenerFor(listener, httpListenerContent)); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
			s.recordError(fmt.Errorf("serve activity resources: %w", err))
		}
	}()
	return nil
}

func activityContentOnlyHandler(resources http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path != "/api/login-notice" && !strings.HasPrefix(r.URL.Path, "/content/activities/")) || path.Clean(r.URL.Path) != r.URL.Path {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		resources.ServeHTTP(w, r)
	})
}
