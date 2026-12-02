package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gails/gails/problem"
)

// RequestID assigns each request an ID, exposes it through RequestIDFrom and
// sets it on the response's X-Request-Id header. An incoming X-Request-Id is
// reused when it is 1-128 characters of [A-Za-z0-9-_.:], so IDs from a
// trusted proxy propagate; anything else is replaced.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(problem.RequestIDHeader)
			if !validRequestID(id) {
				id = newRequestID()
			}
			w.Header().Set(problem.RequestIDHeader, id)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
		})
	}
}

func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error since Go 1.24
	return hex.EncodeToString(b[:])
}

// Logger logs one line per request and installs a request-scoped logger
// (with request_id) retrievable with LoggerFrom. Query strings are not
// logged, since they often carry tokens.
func Logger(base *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			l := base
			if id := RequestIDFrom(r.Context()); id != "" {
				l = base.With("request_id", id)
			}
			sw := wrap(w)
			next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), loggerKey, l)))
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelError
			}
			l.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Int64("bytes", sw.bytes),
				slog.Duration("duration", time.Since(start)),
				slog.String("remote", r.RemoteAddr),
			)
		})
	}
}

// Recover turns a panic into a logged 500 response. http.ErrAbortHandler is
// re-panicked so net/http can abort the connection as intended. If the
// handler had already started writing, the response cannot be replaced, and
// the connection is aborted instead so the client sees a truncated response
// rather than a silently corrupt one.
func Recover(base *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw := wrap(w)
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if v == http.ErrAbortHandler {
					panic(v)
				}
				l := LoggerFrom(r.Context())
				if l == nil {
					l = base
				}
				l.LogAttrs(r.Context(), slog.LevelError, "panic recovered",
					slog.String("panic", fmt.Sprint(v)),
					slog.String("stack", string(debug.Stack())),
				)
				if sw.written() {
					panic(http.ErrAbortHandler)
				}
				problem.Write(sw, fmt.Errorf("panic: %v", v))
			}()
			next.ServeHTTP(sw, r)
		})
	}
}
