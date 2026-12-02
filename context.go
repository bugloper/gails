package gails

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gails/gails/middleware"
	"github.com/gails/gails/problem"
)

type contextKey struct{}

// Context is the per-request handle passed to handlers. It wraps the request
// and response, and implements context.Context by delegating to the
// request's context, so it can be passed directly to anything taking a ctx.
//
// A Context is cancelled when the request ends. Goroutines that outlive the
// request should use context.WithoutCancel(c), and must not write the
// response.
type Context struct {
	app    *App
	req    *http.Request
	rw     responseWriter
	route  *Route
	params []string // unescaped values, aligned with route.paramNames
	m      matcher
	query  url.Values

	// Backing arrays so typical routes need no allocation beyond the
	// Context itself.
	paramBuf [8]string
	matchBuf [8]string
}

func (c *Context) reset(a *App, w http.ResponseWriter, r *http.Request) {
	c.app = a
	c.req = r
	c.rw = responseWriter{ResponseWriter: w, head: r.Method == http.MethodHead}
	c.route = nil
	c.params = c.paramBuf[:0]
	c.m = matcher{method: r.Method, params: c.matchBuf[:0]}
	c.query = nil
}

// --- context.Context ---

// Deadline implements context.Context.
func (c *Context) Deadline() (time.Time, bool) { return c.req.Context().Deadline() }

// Done implements context.Context.
func (c *Context) Done() <-chan struct{} { return c.req.Context().Done() }

// Err implements context.Context.
func (c *Context) Err() error { return c.req.Context().Err() }

// Value implements context.Context.
func (c *Context) Value(key any) any { return c.req.Context().Value(key) }

// --- request ---

// Request returns the underlying request.
func (c *Context) Request() *http.Request { return c.req }

// ResponseWriter returns the response writer. Writing to it directly is fine;
// Written and Status keep working.
func (c *Context) ResponseWriter() http.ResponseWriter { return &c.rw }

// Param returns a path parameter by name, or "" if the route has none.
func (c *Context) Param(name string) string {
	if c.route == nil {
		return ""
	}
	for i, n := range c.route.paramNames {
		if n == name {
			return c.params[i]
		}
	}
	return ""
}

// ParamInt parses a path parameter as an int64. On failure it returns a 404
// problem, as a malformed ID names no resource.
func (c *Context) ParamInt(name string) (int64, error) {
	v := c.Param(name)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, problem.NotFound(fmt.Sprintf("invalid %s %q", name, v))
	}
	return n, nil
}

// Query returns the first value of a query parameter.
func (c *Context) Query(name string) string { return c.QueryValues().Get(name) }

// QueryValues returns the parsed query string. It is parsed once per request.
func (c *Context) QueryValues() url.Values {
	if c.query == nil {
		c.query = c.req.URL.Query()
	}
	return c.query
}

// Header returns a request header.
func (c *Context) Header(name string) string { return c.req.Header.Get(name) }

// Cookie returns a request cookie.
func (c *Context) Cookie(name string) (*http.Cookie, error) { return c.req.Cookie(name) }

// SetCookie adds a Set-Cookie header. An empty Path becomes "/", an unset
// SameSite becomes Lax, and Secure is forced outside development and test.
// Set HttpOnly yourself for cookies scripts must not read.
func (c *Context) SetCookie(ck *http.Cookie) {
	if ck.Path == "" {
		ck.Path = "/"
	}
	if ck.SameSite == 0 { // unset; SameSiteDefaultMode (1) is an explicit choice
		ck.SameSite = http.SameSiteLaxMode
	}
	if !c.app.cfg.Debug() {
		ck.Secure = true
	}
	http.SetCookie(&c.rw, ck)
}

// RoutePattern returns the matched route pattern, e.g. "/posts/{id}".
func (c *Context) RoutePattern() string {
	if c.route == nil {
		return ""
	}
	return c.route.Pattern
}

// RouteName returns the matched route's name, or "".
func (c *Context) RouteName() string {
	if c.route == nil {
		return ""
	}
	return c.route.name
}

// RequestID returns the request ID assigned by the RequestID middleware.
func (c *Context) RequestID() string { return middleware.RequestIDFrom(c.req.Context()) }

// Logger returns the request-scoped logger (with request_id), falling back to
// the app logger.
func (c *Context) Logger() *slog.Logger {
	if l := middleware.LoggerFrom(c.req.Context()); l != nil {
		return l
	}
	return c.app.logger
}

// URL builds the path of a named route; see App.URL.
func (c *Context) URL(name string, params ...any) (string, error) { return c.app.URL(name, params...) }

// --- response ---

// Status returns the response status written so far, or 0.
func (c *Context) Status() int { return c.rw.status }

// Written reports whether the response has started.
func (c *Context) Written() bool { return c.rw.status != 0 }

// JSON writes v as JSON. v is encoded before anything is written, so an
// encoding error becomes a 500 instead of a truncated response.
func (c *Context) JSON(status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("gails: encoding JSON response: %w", err)
	}
	return c.Blob(status, "application/json; charset=utf-8", append(b, '\n'))
}

// Text writes a plain-text response.
func (c *Context) Text(status int, s string) error {
	return c.Blob(status, "text/plain; charset=utf-8", []byte(s))
}

// HTML writes s as an HTML response. s is sent as is, not escaped; build it
// with html/template.
func (c *Context) HTML(status int, s string) error {
	return c.Blob(status, "text/html; charset=utf-8", []byte(s))
}

// Blob writes bytes with the given content type.
func (c *Context) Blob(status int, contentType string, b []byte) error {
	h := c.rw.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(b)))
	c.rw.WriteHeader(status)
	_, err := c.rw.Write(b)
	return err
}

// NoContent writes a status with no body, e.g. 204.
func (c *Context) NoContent(status int) error {
	c.rw.WriteHeader(status)
	return nil
}

// ErrUnsafeRedirect is returned by Redirect for targets outside the app.
var ErrUnsafeRedirect = errors.New("gails: redirect target is not a local path; use RedirectExternal")

// Redirect redirects to a local path ("/posts/1"). Absolute and
// protocol-relative URLs are refused to prevent open redirects; use
// RedirectExternal for those.
func (c *Context) Redirect(status int, target string) error {
	if !isLocalPath(target) {
		return fmt.Errorf("%w: %q", ErrUnsafeRedirect, target)
	}
	return c.redirect(status, target)
}

// RedirectExternal redirects to any URL. Never pass it user input.
func (c *Context) RedirectExternal(status int, target string) error {
	return c.redirect(status, target)
}

// RedirectTo redirects to a named route.
func (c *Context) RedirectTo(status int, name string, params ...any) error {
	u, err := c.app.URL(name, params...)
	if err != nil {
		return err
	}
	return c.redirect(status, u)
}

func (c *Context) redirect(status int, target string) error {
	if status < 300 || status > 399 {
		return fmt.Errorf("gails: redirect status %d is not 3xx", status)
	}
	http.Redirect(&c.rw, c.req, target, status)
	return nil
}

func isLocalPath(s string) bool {
	if s == "" || s[0] != '/' || len(s) > 1 && (s[1] == '/' || s[1] == '\\') {
		return false
	}
	return !strings.ContainsAny(s, "\r\n\t")
}

// File serves a file from disk with http.ServeFile (ranges, conditional
// requests, content type). path is a server-side path: never build it from
// user input without cleaning and confining it.
func (c *Context) File(path string) error {
	http.ServeFile(&c.rw, c.req, path)
	return nil
}

// Attachment serves content as a download named filename.
func (c *Context) Attachment(filename string, modtime time.Time, content io.ReadSeeker) error {
	c.rw.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	http.ServeContent(&c.rw, c.req, filename, modtime, content)
	return nil
}

// responseWriter tracks the status of the response.
type responseWriter struct {
	http.ResponseWriter
	status int
	head   bool // HEAD request: bodies are discarded, as net/http's server does
}

func (w *responseWriter) WriteHeader(code int) {
	if w.status != 0 {
		return // net/http would log "superfluous WriteHeader"; ignore instead
	}
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.head {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil && w.status == 0 {
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}
