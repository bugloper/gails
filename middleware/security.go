package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/gails/gails/problem"
)

// CORSConfig configures CORS.
type CORSConfig struct {
	// AllowedOrigins lists exact origins ("https://app.example.com") or "*".
	AllowedOrigins   []string
	AllowedMethods   []string // default GET, HEAD, POST, PUT, PATCH, DELETE
	AllowedHeaders   []string // default Content-Type, Authorization
	ExposedHeaders   []string
	AllowCredentials bool
	MaxAge           time.Duration // preflight cache; default 10m
}

// CORS answers preflight requests and sets CORS headers on actual requests
// from allowed origins. It panics if credentials are combined with a "*"
// origin, which browsers reject and which would be unsafe if they did not.
func CORS(cfg CORSConfig) Middleware {
	wildcard := false
	allowed := map[string]bool{}
	for _, o := range cfg.AllowedOrigins {
		if o == "*" {
			wildcard = true
		}
		allowed[strings.ToLower(o)] = true
	}
	if wildcard && cfg.AllowCredentials {
		panic("middleware.CORS: AllowCredentials cannot be used with origin \"*\"")
	}
	if len(cfg.AllowedMethods) == 0 {
		cfg.AllowedMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
	}
	if len(cfg.AllowedHeaders) == 0 {
		cfg.AllowedHeaders = []string{"Content-Type", "Authorization"}
	}
	if cfg.MaxAge == 0 {
		cfg.MaxAge = 10 * time.Minute
	}
	methods := strings.Join(cfg.AllowedMethods, ", ")
	headers := strings.Join(cfg.AllowedHeaders, ", ")
	exposed := strings.Join(cfg.ExposedHeaders, ", ")
	maxAge := strconv.Itoa(int(cfg.MaxAge.Seconds()))

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Add("Vary", "Origin")
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			ok := wildcard || allowed[strings.ToLower(origin)]
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if !ok {
				if preflight {
					problem.Write(w, problem.Forbidden("origin not allowed"))
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if wildcard {
				h.Set("Access-Control-Allow-Origin", "*")
			} else {
				h.Set("Access-Control-Allow-Origin", origin)
			}
			if cfg.AllowCredentials {
				h.Set("Access-Control-Allow-Credentials", "true")
			}
			if preflight {
				h.Add("Vary", "Access-Control-Request-Method")
				h.Add("Vary", "Access-Control-Request-Headers")
				h.Set("Access-Control-Allow-Methods", methods)
				h.Set("Access-Control-Allow-Headers", headers)
				h.Set("Access-Control-Max-Age", maxAge)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if exposed != "" {
				h.Set("Access-Control-Expose-Headers", exposed)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Timeout sets a deadline on the request context. It does not buffer or
// interrupt the handler: handlers and the queries they run must respect
// ctx.Done(). A handler returning context.DeadlineExceeded is rendered as 503.
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// BodyLimit rejects bodies larger than n bytes: immediately (413) when the
// declared Content-Length is too large, otherwise as a read error once the
// limit is crossed.
func BodyLimit(n int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > n {
				problem.Write(w, &http.MaxBytesError{Limit: n})
				return
			}
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SecureHeadersConfig lists security headers. Empty fields are not sent.
type SecureHeadersConfig struct {
	ContentSecurityPolicy   string
	FrameOptions            string
	ReferrerPolicy          string
	CrossOriginOpenerPolicy string
	PermissionsPolicy       string
	// HSTSMaxAge enables Strict-Transport-Security. Only set it when the app
	// is always served over HTTPS.
	HSTSMaxAge time.Duration
}

// APISecureHeaders is the default for API applications.
func APISecureHeaders() SecureHeadersConfig {
	return SecureHeadersConfig{
		ContentSecurityPolicy: "default-src 'none'; frame-ancestors 'none'",
		FrameOptions:          "DENY",
		ReferrerPolicy:        "no-referrer",
	}
}

// WebSecureHeaders is the default for full-stack applications.
func WebSecureHeaders() SecureHeadersConfig {
	return SecureHeadersConfig{
		ContentSecurityPolicy:   "default-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; object-src 'none'",
		FrameOptions:            "DENY",
		ReferrerPolicy:          "strict-origin-when-cross-origin",
		CrossOriginOpenerPolicy: "same-origin",
		PermissionsPolicy:       "camera=(), microphone=(), geolocation=()",
	}
}

// SecureHeaders sets security headers on every response. Handlers can still
// override any of them.
func SecureHeaders(cfg SecureHeadersConfig) Middleware {
	type kv struct{ k, v string }
	var hs []kv
	add := func(k, v string) {
		if v != "" {
			hs = append(hs, kv{k, v})
		}
	}
	add("X-Content-Type-Options", "nosniff")
	add("Content-Security-Policy", cfg.ContentSecurityPolicy)
	add("X-Frame-Options", cfg.FrameOptions)
	add("Referrer-Policy", cfg.ReferrerPolicy)
	add("Cross-Origin-Opener-Policy", cfg.CrossOriginOpenerPolicy)
	add("Permissions-Policy", cfg.PermissionsPolicy)
	if cfg.HSTSMaxAge > 0 {
		add("Strict-Transport-Security", fmt.Sprintf("max-age=%d; includeSubDomains", int(cfg.HSTSMaxAge.Seconds())))
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			for _, p := range hs {
				h[p.k] = []string{p.v}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RealIP rewrites r.RemoteAddr from X-Forwarded-For, but only when the
// direct peer is one of the trusted proxies. It takes the right-most address
// that is not itself a trusted proxy, so a client cannot spoof its IP by
// sending its own X-Forwarded-For. Without RealIP, RemoteAddr is the TCP peer.
func RealIP(trusted ...netip.Prefix) Middleware {
	isTrusted := func(a netip.Addr) bool {
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer, err := RemoteIP(r)
			if err == nil && isTrusted(peer) {
				hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
				for i := len(hops) - 1; i >= 0; i-- {
					a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
					if err != nil {
						break
					}
					a = a.Unmap()
					if !isTrusted(a) {
						r2 := r.Clone(r.Context())
						r2.RemoteAddr = netip.AddrPortFrom(a, 0).String()
						r = r2
						break
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RemoteIP parses r.RemoteAddr.
func RemoteIP(r *http.Request) (netip.Addr, error) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err == nil {
		return ap.Addr().Unmap(), nil
	}
	a, err := netip.ParseAddr(r.RemoteAddr)
	return a.Unmap(), err
}

// IPFilter allows a request when its RemoteIP is in allow (or allow is empty)
// and not in deny; others get 403. Use RealIP first when behind a proxy.
func IPFilter(allow, deny []netip.Prefix) Middleware {
	in := func(ps []netip.Prefix, a netip.Addr) bool {
		for _, p := range ps {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, err := RemoteIP(r)
			if err != nil || in(deny, a) || (len(allow) > 0 && !in(allow, a)) {
				problem.Write(w, problem.Forbidden("access denied"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
