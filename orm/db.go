// Package orm is Gails' object-relational mapper: typed, generic queries
// over plain Go structs, with ActiveRecord conventions (table and column
// names, timestamps, callbacks, validations, soft delete, optimistic locking
// and associations) and no hidden global state.
//
//	type Post struct {
//		orm.Model
//		Title     string
//		Published bool
//	}
//
//	posts, err := orm.Query[Post](db).
//		WhereSQL("published = ?", true).
//		OrderSQL("created_at DESC").
//		Limit(20).
//		All(ctx)
//
// See docs/orm.md for the design and its compile-time guarantees and limits.
package orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib" // also registers the "pgx" database/sql driver

	"github.com/gails/gails/config"
	"github.com/gails/gails/orm/dialect"
	"github.com/gails/gails/validate"
)

// executor is satisfied by *sql.DB, *sql.Tx and *sql.Conn.
type executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DB is a database handle: either the connection pool or a transaction on
// it. Every orm function takes a *DB, so code runs unchanged inside and
// outside transactions. A DB is safe for concurrent use; a transaction DB,
// like *sql.Tx, is not.
type DB struct {
	sql       *sql.DB
	exec      executor
	tx        *txState // nil outside a transaction
	dialect   dialect.Dialect
	logger    *slog.Logger
	validator *validate.Validator
	now       func() time.Time
}

type txState struct {
	tx         *sql.Tx
	depth      int
	afterHooks []func(context.Context)
	mu         sync.Mutex
	done       bool
	forTest    bool // see BeginForTest
}

// Option configures a DB.
type Option func(*DB)

// WithLogger logs every statement at debug level (SQL text, argument count
// and duration, never argument values).
func WithLogger(l *slog.Logger) Option { return func(db *DB) { db.logger = l } }

// WithValidator sets the validator used for model validation.
func WithValidator(v *validate.Validator) Option { return func(db *DB) { db.validator = v } }

// WithClock overrides time.Now for timestamps; for tests.
func WithClock(now func() time.Time) Option { return func(db *DB) { db.now = now } }

// Open opens a connection pool for cfg. It does not connect; call Ping (for
// example from an app start hook) to fail fast on bad credentials.
func Open(cfg config.Database, opts ...Option) (*DB, error) {
	if cfg.URL == "" {
		return nil, errors.New("orm: database URL is empty (set DATABASE_URL)")
	}
	d := dialect.Postgres{}
	pcfg, err := pgx.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("orm: %w", err)
	}
	// Scan timestamptz as UTC rather than time.Local, so a record reads back
	// with the same offset Create gave it, whatever the server's time zone.
	sqldb := stdlib.OpenDB(*pcfg, stdlib.OptionAfterConnect(func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{
			Name: "timestamptz", OID: pgtype.TimestamptzOID,
			Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
		})
		return nil
	}))
	sqldb.SetMaxOpenConns(cfg.MaxOpenConns)
	sqldb.SetMaxIdleConns(cfg.MaxIdleConns)
	sqldb.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqldb.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	return New(sqldb, d, opts...), nil
}

// New wraps an existing *sql.DB.
func New(sqldb *sql.DB, d dialect.Dialect, opts ...Option) *DB {
	db := &DB{sql: sqldb, exec: sqldb, dialect: d, logger: slog.New(slog.DiscardHandler), validator: validate.New(), now: time.Now}
	for _, o := range opts {
		o(db)
	}
	return db
}

// Ping verifies the database is reachable.
func (db *DB) Ping(ctx context.Context) error { return db.sql.PingContext(ctx) }

// Close closes the pool. Use it as an app stop hook:
//
//	app.Hook(gails.Hook{Name: "database", OnStart: db.Ping, OnStop: db.Shutdown})
func (db *DB) Close() error { return db.sql.Close() }

// Shutdown is Close with the signature of a lifecycle hook.
func (db *DB) Shutdown(context.Context) error { return db.Close() }

// SQL returns the underlying pool.
func (db *DB) SQL() *sql.DB { return db.sql }

// Dialect returns the SQL dialect.
func (db *DB) Dialect() dialect.Dialect { return db.dialect }

// InTx reports whether db is a transaction.
func (db *DB) InTx() bool { return db.tx != nil }

func (db *DB) withExec(e executor, tx *txState) *DB {
	c := *db
	c.exec, c.tx = e, tx
	return &c
}

// Exec runs a statement written in the dialect's native placeholder syntax
// ($1, $2 for Postgres).
func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	start := time.Now()
	res, err := db.exec.ExecContext(ctx, query, args...)
	db.log(ctx, query, len(args), start, err)
	return res, db.translate(err)
}

func (db *DB) query(ctx context.Context, q string, args []any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := db.exec.QueryContext(ctx, q, args...)
	db.log(ctx, q, len(args), start, err)
	return rows, db.translate(err)
}

func (db *DB) log(ctx context.Context, q string, nargs int, start time.Time, err error) {
	if !db.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	attrs := []slog.Attr{slog.String("sql", q), slog.Int("args", nargs), slog.Duration("duration", time.Since(start))}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	db.logger.LogAttrs(ctx, slog.LevelDebug, "sql", attrs...)
}

func (db *DB) translate(err error) error {
	if err == nil {
		return nil
	}
	return translateError(db.dialect.TranslateError(err))
}

// Tx runs fn in a transaction. If fn returns an error or panics the
// transaction rolls back; otherwise it commits and AfterCommit callbacks run.
// Calling Tx on a transaction DB nests using a savepoint.
func (db *DB) Tx(ctx context.Context, fn func(tx *DB) error) (err error) {
	if db.tx != nil {
		return db.savepoint(ctx, fn)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			if rerr := tx.Rollback(); rerr != nil {
				err = errors.Join(err, rerr)
			}
			return
		}
		err = tx.commit(ctx)
	}()
	return fn(tx)
}

// Begin starts a transaction that you finish with Commit or Rollback.
// Prefer Tx, which cannot leak a transaction.
func (db *DB) Begin(ctx context.Context) (*DB, error) {
	if db.tx != nil {
		return nil, errors.New("orm: Begin called inside a transaction; use Tx for nested transactions")
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, db.translate(err)
	}
	return db.withExec(tx, &txState{tx: tx}), nil
}

// BeginForTest is Begin for wrapping a test in a transaction that is rolled
// back (gailstest.DB). Inside it, each ORM write that is not in an explicit
// Tx runs in its own savepoint, so a write that fails on purpose (a
// duplicate the test provokes) leaves the transaction usable, as the same
// write would in autocommit mode in production. Rails does the same for
// transactional tests.
func (db *DB) BeginForTest(ctx context.Context) (*DB, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	tx.tx.forTest = true
	return tx, nil
}

// write runs one ORM write, in a savepoint when db is a BeginForTest
// transaction and no explicit Tx is open (see BeginForTest).
func (db *DB) write(ctx context.Context, fn func(*DB) error) error {
	if db.tx == nil || !db.tx.forTest {
		return fn(db)
	}
	db.tx.mu.Lock()
	top := db.tx.depth == 0
	db.tx.mu.Unlock()
	if !top {
		return fn(db)
	}
	return db.savepoint(ctx, fn)
}

// Commit commits a transaction started with Begin and runs AfterCommit
// callbacks.
func (db *DB) Commit() error { return db.commit(context.Background()) }

func (db *DB) commit(ctx context.Context) error {
	if db.tx == nil {
		return errors.New("orm: Commit called outside a transaction")
	}
	if err := db.tx.tx.Commit(); err != nil {
		return db.translate(err)
	}
	db.tx.mu.Lock()
	hooks := db.tx.afterHooks
	db.tx.afterHooks, db.tx.done = nil, true
	db.tx.mu.Unlock()
	for _, h := range hooks {
		h(context.WithoutCancel(ctx))
	}
	return nil
}

// Rollback aborts a transaction started with Begin. Rolling back an already
// finished transaction is a no-op.
func (db *DB) Rollback() error {
	if db.tx == nil {
		return errors.New("orm: Rollback called outside a transaction")
	}
	db.tx.mu.Lock()
	db.tx.afterHooks, db.tx.done = nil, true
	db.tx.mu.Unlock()
	if err := db.tx.tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}

func (db *DB) savepoint(ctx context.Context, fn func(tx *DB) error) (err error) {
	db.tx.mu.Lock()
	db.tx.depth++
	name := "gails_sp_" + strconv.Itoa(db.tx.depth)
	hooksBefore := len(db.tx.afterHooks)
	db.tx.mu.Unlock()
	defer func() {
		db.tx.mu.Lock()
		db.tx.depth--
		db.tx.mu.Unlock()
	}()
	if _, err := db.Exec(ctx, "SAVEPOINT "+name); err != nil {
		return err
	}
	rollback := func() error {
		db.tx.mu.Lock()
		db.tx.afterHooks = db.tx.afterHooks[:hooksBefore]
		db.tx.mu.Unlock()
		_, err := db.Exec(context.WithoutCancel(ctx), "ROLLBACK TO SAVEPOINT "+name)
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = rollback()
			panic(p)
		}
	}()
	if err := fn(db); err != nil {
		if rerr := rollback(); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	_, err = db.Exec(ctx, "RELEASE SAVEPOINT "+name)
	return err
}

// afterCommit runs fn after the enclosing transaction commits, or now when
// db is not a transaction. Hooks queued in a rolled-back savepoint are dropped.
func (db *DB) afterCommit(ctx context.Context, fn func(context.Context)) {
	if db.tx == nil {
		fn(ctx)
		return
	}
	db.tx.mu.Lock()
	defer db.tx.mu.Unlock()
	if !db.tx.done {
		db.tx.afterHooks = append(db.tx.afterHooks, fn)
	}
}
