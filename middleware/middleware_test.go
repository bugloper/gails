package middleware

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func ok(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestChainOrder(t *testing.T) {
	var got []string
	mk := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, name); next.ServeHTTP(w, r) })
		}
	}
	serve(Chain(mk("a"), mk("b"))(ok("")), httptest.NewRequest("GET", "/", nil))
	if strings.Join(got, "") != "ab" {
		t.Fatalf("order = %v", got)
	}
}

func TestRequestID(t *testing.T) {
	var seen string
	h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = RequestIDFrom(r.Context()) }))
	w := serve(h, httptest.NewRequest("GET", "/", nil))
	if len(seen) != 32 || w.Header().Get("X-Request-Id") != seen {
		t.Fatalf("generated id %q, header %q", seen, w.Header().Get("X-Request-Id"))
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Request-Id", "upstream-123")
	serve(h, r)
	if seen != "upstream-123" {
		t.Fatalf("valid incoming id not kept: %q", seen)
	}
	r.Header.Set("X-Request-Id", "bad id\n<script>")
	serve(h, r)
	if seen == "bad id\n<script>" {
		t.Fatal("invalid incoming id must be replaced")
	}
}

func TestLoggerAndRecover(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&buf, nil))
	h := Chain(RequestID(), Logger(l), Recover(l))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	w := serve(h, httptest.NewRequest("GET", "/x?token=secret", nil))
	if w.Code != 500 || !strings.Contains(w.Header().Get("Content-Type"), "problem+json") {
		t.Fatalf("status %d type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if strings.Contains(w.Body.String(), "boom") {
		t.Fatal("panic value leaked to client")
	}
	logs := buf.String()
	if !strings.Contains(logs, "panic recovered") || !strings.Contains(logs, `"status":500`) || !strings.Contains(logs, "request_id") {
		t.Fatalf("logs missing fields: %s", logs)
	}
	if strings.Contains(logs, "secret") {
		t.Fatal("query string must not be logged")
	}
}

func TestRecoverAbortsWhenAlreadyWritten(t *testing.T) {
	l := slog.New(slog.DiscardHandler)
	h := Recover(l)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		panic("late")
	}))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Fatalf("expected ErrAbortHandler, got %v", v)
		}
	}()
	serve(h, httptest.NewRequest("GET", "/", nil))
}

func TestCORS(t *testing.T) {
	h := CORS(CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, AllowCredentials: true})(ok("hi"))

	pre := httptest.NewRequest("OPTIONS", "/", nil)
	pre.Header.Set("Origin", "https://app.example.com")
	pre.Header.Set("Access-Control-Request-Method", "PATCH")
	w := serve(h, pre)
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" || w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight: %d %v", w.Code, w.Header())
	}

	evil := httptest.NewRequest("OPTIONS", "/", nil)
	evil.Header.Set("Origin", "https://evil.example")
	evil.Header.Set("Access-Control-Request-Method", "PATCH")
	if w := serve(h, evil); w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed preflight: %d", w.Code)
	}

	simple := httptest.NewRequest("GET", "/", nil)
	simple.Header.Set("Origin", "https://evil.example")
	if w := serve(h, simple); w.Body.String() != "hi" || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("disallowed simple request must pass through without CORS headers")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for * with credentials")
		}
	}()
	CORS(CORSConfig{AllowedOrigins: []string{"*"}, AllowCredentials: true})
}

func TestBodyLimit(t *testing.T) {
	h := BodyLimit(4)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
	}))
	if w := serve(h, httptest.NewRequest("POST", "/", strings.NewReader("too long"))); w.Code != 413 {
		t.Fatalf("declared length: %d", w.Code)
	}
	r := httptest.NewRequest("POST", "/", io.NopCloser(strings.NewReader("too long")))
	r.ContentLength = -1
	if w := serve(h, r); w.Code != 413 {
		t.Fatalf("streamed body: %d", w.Code)
	}
}

func TestTimeout(t *testing.T) {
	var deadline bool
	h := Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, deadline = r.Context().Deadline() }))
	serve(h, httptest.NewRequest("GET", "/", nil))
	if !deadline {
		t.Fatal("no deadline set")
	}
}

func TestSecureHeaders(t *testing.T) {
	cfg := APISecureHeaders()
	cfg.HSTSMaxAge = 365 * 24 * time.Hour
	w := serve(SecureHeaders(cfg)(ok("")), httptest.NewRequest("GET", "/", nil))
	for _, k := range []string{"X-Content-Type-Options", "Content-Security-Policy", "X-Frame-Options", "Referrer-Policy", "Strict-Transport-Security"} {
		if w.Header().Get(k) == "" {
			t.Errorf("missing %s", k)
		}
	}
	if w.Header().Get("Cross-Origin-Opener-Policy") != "" {
		t.Error("empty fields must not be sent")
	}
}

func TestRateLimit(t *testing.T) {
	now := time.Unix(0, 0)
	l := newLimiter(RateLimitConfig{Requests: 2, Per: time.Second}, func() time.Time { return now })
	h := l.middleware(ok(""))
	req := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		return serve(h, r)
	}
	for i := 0; i < 2; i++ {
		if req().Code != 200 {
			t.Fatal("burst should be allowed")
		}
	}
	w := req()
	if w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("RateLimit-Remaining") != "0" {
		t.Fatalf("expected 429, got %d %v", w.Code, w.Header())
	}
	now = now.Add(500 * time.Millisecond)
	if req().Code != 200 {
		t.Fatal("token should refill")
	}
	now = now.Add(time.Hour)
	l.allow("other")
	if _, ok := l.buckets["192.0.2.1"]; ok {
		t.Fatal("idle full bucket should be swept")
	}
}

func TestRateLimitFailsOpenWhenFull(t *testing.T) {
	now := time.Unix(0, 0)
	l := newLimiter(RateLimitConfig{Requests: 1, Per: time.Hour, MaxKeys: 1}, func() time.Time { return now })
	l.allow("a")
	if ok, _, _ := l.allow("b"); !ok {
		t.Fatal("new keys must not be locked out when the table is full")
	}
	if ok, _, _ := l.allow("a"); ok {
		t.Fatal("tracked keys are still limited")
	}
}

func TestRealIPAndIPFilter(t *testing.T) {
	proxy := netip.MustParsePrefix("10.0.0.0/8")
	var got string
	h := RealIP(proxy)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }))

	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:999"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9, 10.0.0.7")
	serve(h, r)
	if a, _ := netip.ParseAddrPort(got); a.Addr().String() != "203.0.113.9" {
		t.Fatalf("got %q, want right-most untrusted hop", got)
	}

	r.RemoteAddr = "198.51.100.1:999" // untrusted peer: header ignored
	serve(h, r)
	if got != "198.51.100.1:999" {
		t.Fatalf("spoofed header honored: %q", got)
	}

	f := IPFilter([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, nil)(ok(""))
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.10:1"
	if serve(f, r).Code != 200 {
		t.Fatal("allowed ip rejected")
	}
	r.RemoteAddr = "198.51.100.1:1"
	if serve(f, r).Code != 403 {
		t.Fatal("disallowed ip accepted")
	}
}

func TestCompress(t *testing.T) {
	payload := strings.Repeat(`{"hello":"world"},`, 100)
	h := Compress(gzip.DefaultCompression)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "br, gzip")
	w := serve(h, r)
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("not compressed")
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(zr)
	if string(body) != payload {
		t.Fatal("round trip mismatch")
	}

	r.Header.Set("Accept-Encoding", "gzip;q=0")
	if serve(h, r).Header().Get("Content-Encoding") != "" {
		t.Fatal("q=0 must disable gzip")
	}

	img := Compress(gzip.DefaultCompression)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	r.Header.Set("Accept-Encoding", "gzip")
	if serve(img, r).Header().Get("Content-Encoding") != "" {
		t.Fatal("binary types must not be compressed")
	}
}

func TestRejectionsAreProblems(t *testing.T) {
	w := serve(IPFilter(nil, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")})(ok("")), httptest.NewRequest("GET", "/", nil))
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || m["status"] != float64(403) {
		t.Fatalf("not a problem document: %s", w.Body)
	}
}
