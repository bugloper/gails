// Package config holds the typed application configuration and loads it from
// defaults, per-environment Go functions, a .env file (development and test
// only) and environment variables, in that order of precedence.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Environment is the name of a runtime environment.
type Environment string

// The standard environments.
const (
	Development Environment = "development"
	Test        Environment = "test"
	Production  Environment = "production"
)

// Config is the complete application configuration.
type Config struct {
	Env      Environment
	AppName  string
	Server   Server
	Log      Log
	Database Database
}

// Database configures the connection pool. URL is a PostgreSQL connection
// string (postgres://user:pass@host:5432/name?sslmode=...); it is usually
// set with DATABASE_URL. Applications without a database leave it empty.
type Database struct {
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// Server configures the HTTP server and its lifecycle.
type Server struct {
	Host string
	Port int

	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration

	// StartupTimeout bounds the total time spent in start hooks.
	StartupTimeout time.Duration
	// ShutdownTimeout bounds draining in-flight requests plus stop hooks.
	ShutdownTimeout time.Duration

	// MaxBodyBytes limits request bodies. Zero disables the default limit.
	MaxBodyBytes int64
}

// Addr returns host:port.
func (s Server) Addr() string { return net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) }

// Log configures the application logger.
type Log struct {
	Level  slog.Level
	Format string // "text" or "json"
}

// Debug reports whether internal error details may be shown to clients.
// It is true in development and test, never in production.
func (c Config) Debug() bool { return c.Env == Development || c.Env == Test }

// Default returns the defaults for env.
func Default(env Environment) Config {
	c := Config{
		Env:     env,
		AppName: "app",
		Server: Server{
			Host:              "127.0.0.1",
			Port:              3000,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
			StartupTimeout:    30 * time.Second,
			ShutdownTimeout:   25 * time.Second,
			MaxBodyBytes:      10 << 20,
		},
		Log: Log{Level: slog.LevelDebug, Format: "text"},
		Database: Database{
			MaxOpenConns:    25,
			MaxIdleConns:    25,
			ConnMaxLifetime: 30 * time.Minute,
			ConnMaxIdleTime: 5 * time.Minute,
		},
	}
	switch env {
	case Production:
		c.Server.Host = "0.0.0.0"
		c.Log = Log{Level: slog.LevelInfo, Format: "json"}
	case Test:
		c.Log.Level = slog.LevelWarn
	}
	return c
}

// Environments maps an environment to a function adjusting its config.
// Generated applications define one in config/environments.
type Environments map[Environment]func(*Config)

// Load builds the configuration for the environment named by GAILS_ENV
// (default "development"), reading .env in development and test.
func Load(envs Environments) (Config, error) {
	lookup := os.LookupEnv
	env := Environment(getenv(lookup, "GAILS_ENV", string(Development)))
	if env == Development || env == Test {
		dot, err := ReadDotEnv(".env")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, err
		}
		lookup = layered(os.LookupEnv, dot)
	}
	return LoadFrom(env, envs, lookup)
}

// LoadFrom builds the configuration for env using lookup for variables.
// It is the deterministic core of Load and is what tests should call.
func LoadFrom(env Environment, envs Environments, lookup func(string) (string, bool)) (Config, error) {
	c := Default(env)
	if fn := envs[env]; fn != nil {
		fn(&c)
	}
	var errs []error
	str := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			*dst = v
		}
	}
	str("GAILS_APP_NAME", &c.AppName)
	str("HOST", &c.Server.Host)
	str("GAILS_LOG_FORMAT", &c.Log.Format)
	str("DATABASE_URL", &c.Database.URL)
	if v, ok := lookup("PORT"); ok {
		p, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("PORT: %q is not an integer", v))
		}
		c.Server.Port = p
	}
	if v, ok := lookup("GAILS_LOG_LEVEL"); ok {
		if err := c.Log.Level.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("GAILS_LOG_LEVEL: %q is not one of debug, info, warn, error", v))
		}
	}
	if v, ok := lookup("GAILS_SHUTDOWN_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("GAILS_SHUTDOWN_TIMEOUT: %q is not a duration (e.g. 25s)", v))
		}
		c.Server.ShutdownTimeout = d
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Validate reports every invalid setting at once.
func (c Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch c.Env {
	case Development, Test, Production:
	default:
		add("env: %q is not one of development, test, production", c.Env)
	}
	if c.Server.Port < 0 || c.Server.Port > 65535 {
		add("server.port: %d is out of range 0-65535", c.Server.Port)
	}
	if c.Server.ShutdownTimeout <= 0 {
		add("server.shutdown_timeout: must be positive")
	}
	if c.Server.StartupTimeout <= 0 {
		add("server.startup_timeout: must be positive")
	}
	if c.Server.ReadHeaderTimeout <= 0 {
		add("server.read_header_timeout: must be positive (guards against slowloris)")
	}
	if c.Server.MaxBodyBytes < 0 {
		add("server.max_body_bytes: must not be negative")
	}
	if c.Database.MaxOpenConns < 0 || c.Database.MaxIdleConns < 0 {
		add("database: pool sizes must not be negative")
	}
	if c.Database.MaxOpenConns > 0 && c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		add("database.max_idle_conns (%d) exceeds max_open_conns (%d)", c.Database.MaxIdleConns, c.Database.MaxOpenConns)
	}
	if c.Log.Format != "text" && c.Log.Format != "json" {
		add("log.format: %q is not one of text, json", c.Log.Format)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	return nil
}

func getenv(lookup func(string) (string, bool), key, def string) string {
	if v, ok := lookup(key); ok && v != "" {
		return v
	}
	return def
}

// layered returns a lookup that prefers primary and falls back to values.
// The process environment always wins over .env, as in Rails' dotenv.
func layered(primary func(string) (string, bool), values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		if v, ok := primary(k); ok {
			return v, true
		}
		v, ok := values[k]
		return v, ok
	}
}

// ReadDotEnv parses a .env file: KEY=VALUE lines, optional "export " prefix,
// '#' comments, and single- or double-quoted values. It never modifies the
// process environment.
func ReadDotEnv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseDotEnv(string(data))
}

// ParseDotEnv parses .env file contents. See ReadDotEnv.
func ParseDotEnv(src string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, fmt.Errorf(".env line %d: expected KEY=VALUE", i+1)
		}
		val = strings.TrimSpace(val)
		switch {
		case len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"':
			uq, err := strconv.Unquote(val)
			if err != nil {
				return nil, fmt.Errorf(".env line %d: %v", i+1, err)
			}
			val = uq
		case len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'':
			val = val[1 : len(val)-1]
		default:
			if j := strings.Index(val, " #"); j >= 0 {
				val = strings.TrimSpace(val[:j])
			}
		}
		out[key] = val
	}
	return out, nil
}
