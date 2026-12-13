package api

import (
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// allowedHostnames are the names this server answers to. The Host check blocks
// DNS rebinding: an attacker page whose record flips to 127.0.0.1 becomes
// same-origin, but the browser still sends the attacker's name in Host.
var allowedHostnames = map[string]struct{}{
	"localhost": {},
	"127.0.0.1": {},
	"[::1]":     {},
	"::1":       {},
}

// hostCheck rejects requests whose Host is not an allowed name. extra is the
// public hostname (empty locally), passed in so the set stays closed.
func hostCheck(logger *slog.Logger, extra string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedHostnames)+1)
	for name := range allowedHostnames {
		allowed[name] = struct{}{}
	}
	if extra = strings.TrimSpace(extra); extra != "" {
		allowed[strings.ToLower(extra)] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := r.Host
			// Host includes the port when non-default.
			if name, _, err := net.SplitHostPort(host); err == nil {
				host = name
			}
			if _, ok := allowed[strings.ToLower(host)]; !ok {
				logger.Warn("rejected request with unexpected Host header",
					"host", r.Host, "path", r.URL.Path)
				writeError(w, logger, http.StatusMisdirectedRequest,
					"unexpected Host header")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// corsMiddleware grants CORS to the one configured frontend origin; exemptPaths
// get 204 with no allow headers, i.e. refused. Hand-rolled because the policy is
// a single exact origin. Also set on GETs: EventSource doesn't preflight but still
// needs Access-Control-Allow-Origin.
func corsMiddleware(allowedOrigin string, exemptPaths ...string) func(http.Handler) http.Handler {
	exempt := make(map[string]struct{}, len(exemptPaths))
	for _, p := range exemptPaths {
		exempt[p] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Vary always, so caches don't serve one origin's response to another.
			w.Header().Add("Vary", "Origin")

			_, isExempt := exempt[r.URL.Path]

			// Empty FrontendOrigin means no CORS; otherwise no-Origin requests match "".
			if !isExempt && allowedOrigin != "" && r.Header.Get("Origin") == allowedOrigin {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", allowedOrigin)
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				// Safe only because the origin is a single exact match. Credentials with a
				// reflected or wildcard origin would hand every site the user's session.
				h.Set("Access-Control-Allow-Credentials", "true")
				// Last-Event-ID isn't safelisted and EventSource sends it on reconnect, so the
				// reconnect preflight needs it or SSE can't resume cross-origin.
				h.Set("Access-Control-Allow-Headers", "Content-Type, Last-Event-ID")
				// 10 minutes: avoids a preflight per POST, policy changes still land quickly.
				h.Set("Access-Control-Max-Age", "600")
			}

			// Preflights end here. 204 without allow headers refuses one.
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			// Browsers always send Origin on cross-origin POST/PUT/DELETE, even unpreflighted
			// ones, and the cookie is SameSite=None when deployed. Refuse any foreign Origin;
			// no Origin (curl) falls through to normal auth.
			if allowedOrigin != "" && r.Method != http.MethodGet && r.Method != http.MethodHead {
				if origin := r.Header.Get("Origin"); origin != "" && origin != allowedOrigin {
					writeError(w, slog.Default(), http.StatusForbidden, "cross-origin request refused")
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// requestLogger logs one line per completed request with status, bytes and duration.
func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			defer func() {
				logger.LogAttrs(r.Context(), slog.LevelInfo, "http request",
					slog.String("request_id", middleware.GetReqID(r.Context())),
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Int("status", ww.Status()),
					slog.Int("bytes", ww.BytesWritten()),
					slog.Duration("duration", time.Since(start)),
				)
			}()

			next.ServeHTTP(ww, r)
		})
	}
}
