package middleware

import (
	"bufio"
	"compress/gzip"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gails/gails/problem"
)

// RateLimitConfig configures RateLimit.
type RateLimitConfig struct {
	// Requests allowed per Per, refilled continuously (token bucket).
	Requests int
	Per      time.Duration
	// Burst is the bucket size; defaults to Requests.
	Burst int
	// Key identifies the client; defaults to RemoteIP. Use RealIP first when
	// behind a proxy, or key by API token / user ID.
	Key func(*http.Request) string
	// MaxKeys bounds memory; default 100,000. When full after evicting idle
	// buckets, new clients are not limited (fail open) rather than locked out.
	MaxKeys int
}

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	cfg       RateLimitConfig
	rate      float64 // tokens per second
	now       func() time.Time
	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

// RateLimit limits requests per client with an in-memory token bucket. Its
// state is per process: with several instances, each enforces its own limit.
func RateLimit(cfg RateLimitConfig) Middleware {
	return newLimiter(cfg, time.Now).middleware
}

func newLimiter(cfg RateLimitConfig, now func() time.Time) *limiter {
	if cfg.Requests <= 0 || cfg.Per <= 0 {
		panic("middleware.RateLimit: Requests and Per must be positive")
	}
	if cfg.Burst <= 0 {
		cfg.Burst = cfg.Requests
	}
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = 100_000
	}
	if cfg.Key == nil {
		cfg.Key = func(r *http.Request) string {
			a, err := RemoteIP(r)
			if err != nil {
				return r.RemoteAddr
			}
			return a.String()
		}
	}
	return &limiter{cfg: cfg, rate: float64(cfg.Requests) / cfg.Per.Seconds(), now: now, buckets: map[string]*bucket{}, lastSweep: now()}
}

// allow takes a token for key and returns the remaining tokens and, when
// denied, how long until one is available.
func (l *limiter) allow(key string) (ok bool, remaining int, retry time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) > time.Minute || len(l.buckets) >= l.cfg.MaxKeys {
		l.sweep(now)
	}
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= l.cfg.MaxKeys {
			return true, l.cfg.Burst - 1, 0
		}
		b = &bucket{tokens: float64(l.cfg.Burst), last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(float64(l.cfg.Burst), b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false, 0, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return true, int(b.tokens), 0
}

// sweep drops buckets that have refilled completely; they are
// indistinguishable from new ones.
func (l *limiter) sweep(now time.Time) {
	full := time.Duration(float64(l.cfg.Burst) / l.rate * float64(time.Second))
	for k, b := range l.buckets {
		if now.Sub(b.last) >= full {
			delete(l.buckets, k)
		}
	}
	l.lastSweep = now
}

func (l *limiter) middleware(next http.Handler) http.Handler {
	limit := strconv.Itoa(l.cfg.Burst)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, remaining, retry := l.allow(l.cfg.Key(r))
		h := w.Header()
		h.Set("RateLimit-Limit", limit)
		h.Set("RateLimit-Remaining", strconv.Itoa(remaining))
		if !ok {
			h.Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			problem.Write(w, problem.TooManyRequests("rate limit exceeded"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Compress gzips responses for clients that accept it, when the response
// content type is textual (text/*, JSON, JavaScript, XML, SVG) and not already
// encoded. level is a compress/gzip level; use gzip.DefaultCompression.
func Compress(level int) Middleware {
	if _, err := gzip.NewWriterLevel(nil, level); err != nil {
		panic("middleware.Compress: " + err.Error())
	}
	pool := &sync.Pool{New: func() any {
		gw, _ := gzip.NewWriterLevel(nil, level)
		return gw
	}}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Accept-Encoding")
			if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
				next.ServeHTTP(w, r)
				return
			}
			cw := &compressWriter{ResponseWriter: w, pool: pool}
			defer cw.close()
			next.ServeHTTP(cw, r)
		})
	}
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			q := strings.TrimSpace(params)
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}

func compressible(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch {
	case strings.HasPrefix(mt, "text/"),
		mt == "application/json", strings.HasSuffix(mt, "+json"),
		mt == "application/javascript", mt == "application/xml", strings.HasSuffix(mt, "+xml"),
		mt == "image/svg+xml":
		return true
	}
	return false
}

type compressWriter struct {
	http.ResponseWriter
	pool        *sync.Pool
	gz          *gzip.Writer
	wroteHeader bool
}

func (c *compressWriter) WriteHeader(code int) {
	if c.wroteHeader {
		return
	}
	c.wroteHeader = true
	h := c.Header()
	if code >= 200 && code != http.StatusNoContent && code != http.StatusNotModified &&
		h.Get("Content-Encoding") == "" && compressible(h.Get("Content-Type")) {
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		h.Del("Accept-Ranges")
		c.gz = c.pool.Get().(*gzip.Writer)
		c.gz.Reset(c.ResponseWriter)
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *compressWriter) Write(b []byte) (int, error) {
	if !c.wroteHeader {
		if c.Header().Get("Content-Type") == "" {
			c.Header().Set("Content-Type", http.DetectContentType(b))
		}
		c.WriteHeader(http.StatusOK)
	}
	if c.gz != nil {
		return c.gz.Write(b)
	}
	return c.ResponseWriter.Write(b)
}

func (c *compressWriter) Flush() {
	if c.gz != nil {
		_ = c.gz.Flush()
	}
	_ = http.NewResponseController(c.ResponseWriter).Flush()
}

func (c *compressWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(c.ResponseWriter).Hijack()
}

func (c *compressWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *compressWriter) close() {
	if c.gz == nil {
		return
	}
	_ = c.gz.Close()
	c.gz.Reset(nil)
	c.pool.Put(c.gz)
	c.gz = nil
}
