package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
)

type ctxKey int

const principalKey ctxKey = iota

func principal(ctx context.Context) *auth.Principal {
	p, _ := ctx.Value(principalKey).(*auth.Principal)
	return p
}

// statusRecorder captures the response status for access logs.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush and deadlines (SSE).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// withCorrelation assigns a correlation ID, recovers panics as opaque 500s
// and writes one structured access-log line per request. Client-supplied
// IP headers such as X-Forwarded-For are never trusted or logged as the
// client address.
func withCorrelation(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cid := httpx.NewCorrelationID()
		r = r.WithContext(httpx.WithCorrelationID(r.Context(), cid))
		w.Header().Set(httpx.CorrelationHeader, cid)
		rec := &statusRecorder{ResponseWriter: w}
		start := time.Now()
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("panic", "correlation_id", cid, "panic", v, "stack", string(debug.Stack()))
				if rec.status == 0 {
					httpx.WriteError(rec, r, httpx.Errorf(http.StatusInternalServerError, api.CodeInternal, "unexpected error"))
				}
			}
			lvl := slog.LevelDebug
			if rec.status >= 500 {
				lvl = slog.LevelError
			} else if rec.status >= 400 {
				lvl = slog.LevelInfo
			}
			log.Log(r.Context(), lvl, "request", "correlation_id", cid, "method", r.Method,
				"path", r.URL.Path, "status", rec.status, "duration_ms", time.Since(start).Milliseconds(),
				"remote", r.RemoteAddr)
		}()
		next.ServeHTTP(rec, r)
	})
}

// hostAllowlist rejects requests whose Host header is not one of ours. This
// defeats DNS rebinding: a hostile page that resolves its own name to
// 127.0.0.1 still sends its own name as Host.
func hostAllowlist(allowed map[string]bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[strings.ToLower(r.Host)] {
			httpx.WriteError(w, r, httpx.Errorf(http.StatusBadRequest, api.CodeBadRequest, "unrecognised Host header"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders sets a strict CSP and related headers on every response.
func securityHeaders(tls bool, next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), usb=(), payment=()")
		if tls {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// originCheck rejects state-changing requests from other origins. Browsers
// always send Origin on cross-origin POST/PUT/PATCH/DELETE; requests without
// Origin (agents, curl) still need their own credentials. No CORS headers
// are ever sent, so cross-origin reads are blocked by the browser too.
func originCheck(allowed map[string]bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !safeMethod(r.Method) {
			if o := r.Header.Get("Origin"); o != "" && !allowed[strings.ToLower(o)] {
				httpx.WriteError(w, r, httpx.Errorf(http.StatusForbidden, api.CodeForbidden, "cross-origin request refused"))
				return
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				httpx.WriteError(w, r, httpx.Errorf(http.StatusForbidden, api.CodeForbidden, "cross-site request refused"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// AllowedHosts returns the Host header values the server answers to.
func AllowedHosts(listenHost string, port int, extra []string) map[string]bool {
	out := map[string]bool{}
	p := strconv.Itoa(port)
	add := func(h string) {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			return
		}
		if _, _, err := net.SplitHostPort(h); err == nil {
			out[h] = true
			return
		}
		out[net.JoinHostPort(strings.Trim(h, "[]"), p)] = true
		if port == 80 || port == 443 {
			out[h] = true
		}
	}
	for _, h := range append([]string{listenHost, "localhost", "127.0.0.1", "::1"}, extra...) {
		add(h)
	}
	return out
}

// AllowedOrigins derives browser origins from the allowed hosts.
func AllowedOrigins(hosts map[string]bool, tls bool, extra []string) map[string]bool {
	out := map[string]bool{}
	scheme := "http://"
	if tls {
		scheme = "https://"
	}
	for h := range hosts {
		out[scheme+h] = true
	}
	for _, o := range extra {
		if u, err := url.Parse(o); err == nil && u.Scheme != "" && u.Host != "" {
			out[strings.ToLower(u.Scheme+"://"+u.Host)] = true
		}
	}
	return out
}
