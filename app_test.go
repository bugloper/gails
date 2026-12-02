package gails_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gails/gails"
	"github.com/gails/gails/config"
	"github.com/gails/gails/gailstest"
	"github.com/gails/gails/problem"
)

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func failing(err error) gails.HandlerFunc { return func(*gails.Context) error { return err } }

func TestErrorRendering(t *testing.T) {
	secret := errors.New("dial tcp 10.0.0.3:5432: connection refused")
	build := func(env config.Environment, p func(config.Config, ...gails.Option) *gails.App) *gails.App {
		app := p(config.Default(env), gails.WithLogger(discardLogger()))
		app.Get("/internal", failing(fmt.Errorf("loading: %w", secret)))
		app.Get("/conflict", failing(problem.Conflict("slug taken").With("field", "slug")))
		app.Get("/panic", func(*gails.Context) error { panic("kaboom") })
		app.Get("/timeout", failing(context.DeadlineExceeded))
		return app
	}

	prod := gailstest.New(t, build(config.Production, gails.NewAPI))
	res := prod.Get("/internal").AssertStatus(500).AssertHeader("Content-Type", "application/problem+json")
	if strings.Contains(string(res.Body), "10.0.0.3") {
		t.Fatalf("production leaked internal error: %s", res.Body)
	}
	if id, _ := res.JSONPath("request_id"); id == nil || id == "" {
		t.Errorf("request_id missing: %s", res.Body)
	}
	prod.Get("/conflict").AssertStatus(409).AssertJSONPath("detail", "slug taken").AssertJSONPath("field", "slug")
	prod.Get("/panic").AssertStatus(500).AssertHeader("Content-Type", "application/problem+json")
	prod.Get("/timeout").AssertStatus(503)

	dev := gailstest.New(t, build(config.Development, gails.NewAPI))
	dev.Get("/internal").AssertStatus(500).AssertBodyContains("connection refused")

	html := gailstest.New(t, build(config.Production, gails.New))
	html.Get("/conflict", gailstest.Header("Accept", "text/html,application/xhtml+xml")).
		AssertStatus(409).AssertHeader("Content-Type", "text/html; charset=utf-8").AssertBodyContains("slug taken")
	html.Get("/conflict", gailstest.Header("Accept", "application/json")).AssertHeader("Content-Type", "application/problem+json")
	// API apps never render HTML.
	prod.Get("/conflict", gailstest.Header("Accept", "text/html")).AssertHeader("Content-Type", "application/problem+json")
}

func TestErrorAfterWriteIsNotRendered(t *testing.T) {
	app := newApp()
	var seen error
	app.OnError(func(_ *gails.Context, err error) { seen = err })
	app.Get("/", func(c *gails.Context) error {
		_ = c.Text(200, "partial")
		return errors.New("late failure")
	})
	gailstest.New(t, app).Get("/").AssertStatus(200).AssertBodyContains("partial")
	if seen == nil || seen.Error() != "late failure" {
		t.Fatalf("observer not called: %v", seen)
	}
}

func TestProfiles(t *testing.T) {
	handler := func(c *gails.Context) error { return c.NoContent(http.StatusNoContent) }
	api := newApp()
	api.Post("/x", handler)
	web := gails.New(config.Default(config.Test), gails.WithLogger(discardLogger()))
	web.Post("/x", handler)
	if api.Profile() != gails.ProfileAPI || web.Profile() != gails.ProfileFullStack {
		t.Fatal("wrong profiles")
	}

	cross := gailstest.Header("Sec-Fetch-Site", "cross-site")
	// Full-stack apps reject cross-origin browser form posts (CSRF); API apps,
	// which authenticate with tokens rather than ambient cookies, do not.
	gailstest.New(t, web).Post("/x", nil, cross).AssertStatus(http.StatusForbidden).AssertHeader("Content-Type", "application/problem+json")
	gailstest.New(t, web).Post("/x", nil, gailstest.Header("Sec-Fetch-Site", "same-origin")).AssertStatus(http.StatusNoContent)
	gailstest.New(t, api).Post("/x", nil, cross).AssertStatus(http.StatusNoContent)

	apiRes := gailstest.New(t, api).Post("/x", nil)
	apiRes.AssertHeader("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'").AssertHeader("Cross-Origin-Opener-Policy", "")
	gailstest.New(t, web).Post("/x", nil).AssertHeader("Cross-Origin-Opener-Policy", "same-origin")
	if apiRes.Header.Get("X-Request-Id") == "" {
		t.Error("default middleware missing")
	}

	bare := newApp(gails.WithoutDefaultMiddleware())
	bare.Post("/x", handler)
	if gailstest.New(t, bare).Post("/x", nil).Header.Get("X-Request-Id") != "" {
		t.Error("WithoutDefaultMiddleware still installed defaults")
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestServeLifecycle(t *testing.T) {
	var (
		mu    sync.Mutex
		trace []string
	)
	record := func(s string) func(context.Context) error {
		return func(context.Context) error { mu.Lock(); trace = append(trace, s); mu.Unlock(); return nil }
	}
	app := newApp()
	app.Hook(gails.Hook{Name: "db", OnStart: record("start db"), OnStop: record("stop db")})
	app.Hook(gails.Hook{Name: "jobs", OnStart: record("start jobs"), OnStop: record("stop jobs")})

	inFlight := make(chan struct{})
	release := make(chan struct{})
	app.Get("/slow", func(c *gails.Context) error {
		close(inFlight)
		<-release
		return c.Text(200, "finished")
	})
	app.Get("/up", app.Health)

	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx, ln) }()

	url := "http://" + ln.Addr().String()
	resc := make(chan string, 1)
	go func() {
		res, err := http.Get(url + "/slow")
		if err != nil {
			resc <- "error: " + err.Error()
			return
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		resc <- string(b)
	}()
	<-inFlight
	cancel() // like SIGTERM, while /slow is in flight

	time.Sleep(50 * time.Millisecond)
	gailstest.New(t, app).Get("/up").AssertStatus(http.StatusServiceUnavailable).AssertJSONPath("status", "draining")
	close(release)

	if got := <-resc; got != "finished" {
		t.Fatalf("in-flight request not drained: %q", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if got := strings.Join(trace, ","); got != "start db,start jobs,stop jobs,stop db" {
		t.Fatalf("hook order = %s", got)
	}
}

func TestStartFailureStopsStartedHooks(t *testing.T) {
	var trace []string
	app := newApp()
	app.Hook(gails.Hook{Name: "db",
		OnStart: func(context.Context) error { trace = append(trace, "start db"); return nil },
		OnStop:  func(context.Context) error { trace = append(trace, "stop db"); return nil }})
	app.Hook(gails.Hook{Name: "cache", OnStart: func(context.Context) error { return errors.New("redis unreachable") },
		OnStop: func(context.Context) error { trace = append(trace, "stop cache"); return nil }})
	app.OnStart(func(context.Context) error { trace = append(trace, "never"); return nil })

	err := app.Serve(context.Background(), listen(t))
	if err == nil || !strings.Contains(err.Error(), `start hook cache: redis unreachable`) {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(trace, ","); got != "start db,stop db" {
		t.Fatalf("trace = %s", got)
	}
}

func TestShutdownTimeoutCancelsRequests(t *testing.T) {
	cfg := config.Default(config.Test)
	cfg.Server.ShutdownTimeout = 100 * time.Millisecond
	app := gails.NewAPI(cfg, gails.WithLogger(discardLogger()))
	inFlight := make(chan struct{})
	canceled := make(chan struct{})
	app.Get("/stuck", func(c *gails.Context) error {
		close(inFlight)
		<-c.Done() // respects cancellation only
		close(canceled)
		return c.Err()
	})
	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx, ln) }()
	go func() {
		if res, err := http.Get("http://" + ln.Addr().String() + "/stuck"); err == nil {
			res.Body.Close()
		}
	}()
	<-inFlight
	cancel()
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "draining requests") {
		t.Fatalf("expected drain timeout error, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("request context was not canceled after the drain deadline")
	}
}

func TestRunArgs(t *testing.T) {
	app := newApp()
	var got []string
	app.AddCommands(gails.Command{Name: "db:migrate", Summary: "Migrate", Run: func(_ context.Context, args []string) error {
		got = args
		return nil
	}})
	if err := app.RunArgs(context.Background(), []string{"db:migrate", "--to", "42"}); err != nil || strings.Join(got, " ") != "--to 42" {
		t.Fatalf("custom command: %v %v", err, got)
	}
	if err := app.RunArgs(context.Background(), []string{"nope"}); !errors.Is(err, gails.ErrUsage) {
		t.Fatalf("unknown command err = %v", err)
	}
	mustPanic(t, "already defined", func() {
		app.AddCommands(gails.Command{Name: "routes", Run: func(context.Context, []string) error { return nil }})
	})
}
