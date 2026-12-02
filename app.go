// Package gails is a Rails-inspired web framework for Go.
//
// An application is an *App built with New (full-stack) or NewAPI (API-only).
// Both share routing, controllers, middleware, binding, validation and error
// handling; the profile decides which components are constructed and how
// errors are rendered.
//
//	app := gails.NewAPI(cfg)
//	app.Resources("posts", controllers.Posts{DB: db})
//	if err := app.Run(); err != nil {
//		log.Fatal(err)
//	}
package gails

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gails/gails/config"
	"github.com/gails/gails/middleware"
	"github.com/gails/gails/problem"
	"github.com/gails/gails/validate"
)

// HandlerFunc handles a request. A returned error is rendered by the App:
// *problem.Error and validation errors keep their status, anything else is
// a 500 whose details are only shown in development and test.
type HandlerFunc func(*Context) error

// Middleware is standard net/http middleware.
type Middleware = func(http.Handler) http.Handler

// Data is a convenience map for ad-hoc response payloads.
type Data = map[string]any

// Profile is the application mode.
type Profile int

// The application profiles.
const (
	ProfileAPI Profile = iota + 1
	ProfileFullStack
)

func (p Profile) String() string {
	switch p {
	case ProfileAPI:
		return "api"
	case ProfileFullStack:
		return "full-stack"
	}
	return "unknown"
}

// App is a Gails application. It is an http.Handler.
type App struct {
	*Router

	cfg       config.Config
	profile   Profile
	logger    *slog.Logger
	validator *validate.Validator
	defaults  bool

	global  []Middleware
	tree    node
	routes  []*Route
	names   map[string]*Route
	handler http.Handler
	once    sync.Once
	frozen  atomic.Bool

	hooks     []Hook
	commands  []Command
	observers []func(*Context, error)
	draining  atomic.Bool
	stdout    io.Writer
}

// Option customizes an App.
type Option func(*App)

// WithLogger sets the application logger. The default writes to stdout using
// cfg.Log (text in development, JSON in production).
func WithLogger(l *slog.Logger) Option { return func(a *App) { a.logger = l } }

// WithValidator sets the validator used by Bind, for custom rules.
func WithValidator(v *validate.Validator) Option { return func(a *App) { a.validator = v } }

// WithoutDefaultMiddleware disables the default stack (request ID, logging,
// panic recovery, security headers, body limit and, for full-stack apps,
// cross-origin request protection). Install your own with Use.
func WithoutDefaultMiddleware() Option { return func(a *App) { a.defaults = false } }

// NewAPI returns an API-only application: problem+json errors and no
// full-stack components.
func NewAPI(cfg config.Config, opts ...Option) *App { return newApp(cfg, ProfileAPI, opts) }

// New returns a full-stack application. In addition to the API profile it
// installs cross-origin request protection (CSRF) and browser security
// headers, and renders HTML error pages for browser requests. Views,
// sessions and assets arrive in Phase 4 of the roadmap.
func New(cfg config.Config, opts ...Option) *App { return newApp(cfg, ProfileFullStack, opts) }

func newApp(cfg config.Config, p Profile, opts []Option) *App {
	a := &App{cfg: cfg, profile: p, defaults: true, names: map[string]*Route{}, stdout: os.Stdout}
	a.Router = &Router{app: a, root: true}
	for _, o := range opts {
		o(a)
	}
	if a.logger == nil {
		a.logger = defaultLogger(cfg)
	}
	if a.validator == nil {
		a.validator = validate.New()
	}
	return a
}

func defaultLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Log.Level}
	if cfg.Log.Format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

// Config returns the application configuration.
func (a *App) Config() config.Config { return a.cfg }

// Profile returns the application profile.
func (a *App) Profile() Profile { return a.profile }

// Logger returns the application logger.
func (a *App) Logger() *slog.Logger { return a.logger }

// OnError registers an observer called with every error a handler returns,
// after it is logged and before it is rendered. Use it for error trackers.
func (a *App) OnError(fn func(*Context, error)) {
	a.mustNotBeFrozen()
	a.observers = append(a.observers, fn)
}

func (a *App) mustNotBeFrozen() {
	if a.frozen.Load() {
		panic("gails: the app is already serving; register routes, middleware and hooks before Run")
	}
}

func (a *App) defaultMiddleware() []Middleware {
	mws := []Middleware{
		middleware.RequestID(),
		middleware.Logger(a.logger),
		middleware.Recover(a.logger),
	}
	if a.profile == ProfileFullStack {
		mws = append(mws, middleware.SecureHeaders(middleware.WebSecureHeaders()))
		cop := http.NewCrossOriginProtection()
		cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			problem.Write(w, problem.Forbidden("cross-origin request rejected"))
		}))
		mws = append(mws, cop.Handler)
	} else {
		mws = append(mws, middleware.SecureHeaders(middleware.APISecureHeaders()))
	}
	if n := a.cfg.Server.MaxBodyBytes; n > 0 {
		mws = append(mws, middleware.BodyLimit(n))
	}
	return mws
}

// Handler freezes the app and returns its http.Handler. Further registration
// panics. ServeHTTP and Run call it implicitly.
func (a *App) Handler() http.Handler {
	a.once.Do(func() {
		var mws []Middleware
		if a.defaults {
			mws = a.defaultMiddleware()
		}
		mws = append(mws, a.global...)
		var h http.Handler = http.HandlerFunc(a.dispatch)
		for i := len(mws) - 1; i >= 0; i-- {
			h = mws[i](h)
		}
		a.handler = h
		a.frozen.Store(true)
	})
	return a.handler
}

// ServeHTTP implements http.Handler.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.Handler().ServeHTTP(w, r) }

func (a *App) dispatch(w http.ResponseWriter, r *http.Request) {
	// A fresh Context per request, never pooled: it is a context.Context,
	// and code it is passed to may use it after the handler returns
	// (database/sql reads ctx.Err() from a goroutine after closing rows).
	c := &Context{}
	c.reset(a, w, r)

	path := r.URL.EscapedPath()
	if r.Method != http.MethodConnect && path != "*" {
		if clean := cleanPath(path); clean != path {
			a.redirectPath(c, clean)
			return
		}
	}

	rt := c.m.find(&a.tree, strings.TrimPrefix(path, "/"), path == "/")
	if rt == nil {
		pathNode := c.m.pathNode
		if pathNode == nil && len(path) > 1 && strings.HasSuffix(path, "/") {
			trimmed := strings.TrimSuffix(path, "/")
			probe := matcher{method: http.MethodGet}
			if probe.find(&a.tree, strings.TrimPrefix(trimmed, "/"), false); probe.pathNode != nil {
				a.redirectPath(c, trimmed)
				return
			}
		}
		switch {
		case pathNode == nil:
			a.handleError(c, problem.NotFound("no route matches "+r.Method+" "+r.URL.Path))
		case r.Method == http.MethodOptions:
			w.Header().Set("Allow", pathNode.allowed())
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Allow", pathNode.allowed())
			a.handleError(c, problem.New(http.StatusMethodNotAllowed, r.Method+" is not allowed on "+r.URL.Path))
		}
		return
	}

	c.route = rt
	for _, v := range c.m.params {
		c.params = append(c.params, unescape(v))
	}
	if rt.chained == nil {
		a.invoke(c, rt.h)
		return
	}
	rt.chained.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, c)))
}

func (a *App) redirectPath(c *Context, p string) {
	u := *c.req.URL
	u.Path, u.RawPath = "", ""
	target := p
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	code := http.StatusMovedPermanently
	if c.req.Method != http.MethodGet && c.req.Method != http.MethodHead {
		code = http.StatusPermanentRedirect
	}
	http.Redirect(&c.rw, c.req, target, code)
}

func (a *App) invoke(c *Context, h HandlerFunc) {
	if err := h(c); err != nil {
		a.handleError(c, err)
	}
}

func (a *App) handleError(c *Context, err error) {
	p := problem.From(err)
	attrs := []any{slog.Int("status", p.Status), slog.String("error", err.Error())}
	if c.route != nil {
		attrs = append(attrs, slog.String("route", c.route.Pattern))
	}
	switch {
	case p.Status >= 500 && p.Status != 503:
		c.Logger().Error("request failed", attrs...)
	case p.Status == 499:
		c.Logger().Info("request canceled by client", attrs...)
	default:
		c.Logger().Debug("request error", attrs...)
	}
	for _, fn := range a.observers {
		fn(c, err)
	}
	if c.Written() {
		return // the response has started; nothing more can be sent
	}
	if a.cfg.Debug() && p.Status >= 500 && p.Detail == "" {
		q := *p
		q.Detail = err.Error()
		p = &q
	}
	if a.profile == ProfileFullStack && wantsHTML(c.req) {
		renderHTMLError(&c.rw, p)
		return
	}
	problem.Render(&c.rw, p)
}

// --- lifecycle ---

// Hook is a start/stop pair run around serving. Hooks start in registration
// order and stop in reverse; if a start fails, the hooks already started are
// stopped.
type Hook struct {
	Name    string
	OnStart func(context.Context) error
	OnStop  func(context.Context) error
}

// Hook registers a lifecycle hook.
func (a *App) Hook(h Hook) {
	a.mustNotBeFrozen()
	a.hooks = append(a.hooks, h)
}

// OnStart registers a start-only hook.
func (a *App) OnStart(fn func(context.Context) error) { a.Hook(Hook{OnStart: fn}) }

// OnStop registers a stop-only hook.
func (a *App) OnStop(fn func(context.Context) error) { a.Hook(Hook{OnStop: fn}) }

func hookName(h Hook, i int) string {
	if h.Name != "" {
		return h.Name
	}
	return fmt.Sprintf("#%d", i+1)
}

// start runs start hooks and returns how many completed.
func (a *App) start(ctx context.Context) (int, error) {
	for i, h := range a.hooks {
		if h.OnStart == nil {
			continue
		}
		if err := h.OnStart(ctx); err != nil {
			return i, fmt.Errorf("start hook %s: %w", hookName(h, i), err)
		}
	}
	return len(a.hooks), nil
}

// stop runs the stop hooks of the first n hooks in reverse order.
func (a *App) stop(ctx context.Context, n int) error {
	var errs []error
	for i := n - 1; i >= 0; i-- {
		h := a.hooks[i]
		if h.OnStop == nil {
			continue
		}
		if err := h.OnStop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("stop hook %s: %w", hookName(h, i), err))
		}
	}
	return errors.Join(errs...)
}

// Serve runs start hooks, serves on ln until ctx is canceled, then shuts down
// gracefully: in-flight requests drain and stop hooks run, together bounded
// by cfg.Server.ShutdownTimeout. It returns nil after a clean shutdown.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	h := a.Handler()
	sc := a.cfg.Server

	startCtx, cancelStart := context.WithTimeout(ctx, sc.StartupTimeout)
	started, err := a.start(startCtx)
	cancelStart()
	if err != nil {
		_ = ln.Close()
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sc.ShutdownTimeout)
		defer cancel()
		return errors.Join(err, a.stop(stopCtx, started))
	}

	// Request contexts are not canceled by the shutdown signal, only when the
	// drain deadline passes, so in-flight requests can finish.
	baseCtx, cancelBase := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelBase()
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: sc.ReadHeaderTimeout,
		ReadTimeout:       sc.ReadTimeout,
		WriteTimeout:      sc.WriteTimeout,
		IdleTimeout:       sc.IdleTimeout,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ErrorLog:          slog.NewLogLogger(a.logger.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	a.draining.Store(false)
	a.logger.Info("listening", "addr", ln.Addr().String(), "env", string(a.cfg.Env), "profile", a.profile.String())

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errc:
	}

	a.draining.Store(true)
	a.logger.Info("shutting down", "timeout", sc.ShutdownTimeout.String())
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sc.ShutdownTimeout)
	defer cancel()
	var shutdownErr error
	if err := srv.Shutdown(stopCtx); err != nil {
		shutdownErr = fmt.Errorf("draining requests: %w", err)
		_ = srv.Close()
	}
	cancelBase()
	stopErr := a.stop(stopCtx, started)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return errors.Join(fmt.Errorf("serving: %w", serveErr), shutdownErr, stopErr)
	}
	if err := errors.Join(shutdownErr, stopErr); err != nil {
		return err
	}
	a.logger.Info("stopped")
	return nil
}

// Health is a liveness/readiness handler: 200 while serving, 503 once
// shutdown has begun so load balancers stop routing new traffic.
//
//	app.Get("/up", app.Health)
func (a *App) Health(c *Context) error {
	c.ResponseWriter().Header().Set("Cache-Control", "no-store")
	if a.draining.Load() {
		return c.JSON(http.StatusServiceUnavailable, Data{"status": "draining"})
	}
	return c.JSON(http.StatusOK, Data{"status": "ok"})
}
