// Package migrate is Gails' migration engine: a Go DSL for schema changes,
// a schema_migrations table, and an advisory lock so concurrent deploys
// apply migrations one at a time (ADR-0010).
package migrate

import (
	"context"
	"fmt"
	"hash/fnv"
	"slices"
	"time"

	"github.com/gails/gails/orm"
)

// Migration is one schema change. Version is a YYYYMMDDHHMMSS timestamp
// from the generator. When Down is nil, it is derived by reversing Up's
// operations in reverse order; rolling back fails if one is irreversible
// (DropTable, RemoveColumn, RemoveIndex, SQL).
type Migration struct {
	Version int64
	Name    string
	Up      func(b *Builder)
	Down    func(b *Builder)
	// NoTransaction runs the migration outside a transaction, for
	// statements Postgres refuses inside one (CREATE INDEX CONCURRENTLY).
	NoTransaction bool
}

// Migrator applies and reverts migrations.
type Migrator struct {
	db         *orm.DB
	migrations []Migration
	// Log receives one line per applied or reverted migration.
	Log func(format string, args ...any)
}

// New validates migrations (unique, positive versions; Up set) and returns
// a migrator.
func New(db *orm.DB, migrations []Migration) (*Migrator, error) {
	ms := slices.Clone(migrations)
	slices.SortFunc(ms, func(a, b Migration) int { return cmpInt(a.Version, b.Version) })
	for i, m := range ms {
		if m.Version <= 0 || m.Up == nil {
			return nil, fmt.Errorf("migrate: migration %d %q needs a positive Version and an Up", m.Version, m.Name)
		}
		if i > 0 && ms[i-1].Version == m.Version {
			return nil, fmt.Errorf("migrate: duplicate version %d (%s, %s)", m.Version, ms[i-1].Name, m.Name)
		}
	}
	return &Migrator{db: db, migrations: ms, Log: func(string, ...any) {}}, nil
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

const table = "schema_migrations"

// lockKey is the advisory lock key, derived from a fixed name so every
// Gails app (and every replica of one) uses the same key per database.
var lockKey = func() int64 {
	h := fnv.New64a()
	h.Write([]byte("gails_migrations"))
	return int64(h.Sum64())
}()

// lockPoll is how often a waiting migrator retries the lock.
const lockPoll = 100 * time.Millisecond

// withLock runs fn holding the migration advisory lock on a dedicated
// connection; other migrators wait until it is released.
func (m *Migrator) withLock(ctx context.Context, fn func() error) error {
	conn, err := m.db.SQL().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	d := m.db.Dialect()
	for {
		ok, err := d.TryLock(ctx, conn, lockKey)
		if err != nil {
			return fmt.Errorf("migrate: taking the migration lock: %w", err)
		}
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("migrate: waiting for another migrator: %w", ctx.Err())
		case <-time.After(lockPoll):
		}
	}
	defer func() { _ = d.Unlock(context.WithoutCancel(ctx), conn, lockKey) }()
	if err := m.ensureTable(ctx); err != nil {
		return err
	}
	return fn()
}

func (m *Migrator) ensureTable(ctx context.Context) error {
	q := m.db.Dialect().QuoteIdent
	_, err := m.db.Exec(ctx, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (%s bigint PRIMARY KEY, %s timestamptz NOT NULL DEFAULT now())",
		q(table), q("version"), q("applied_at")))
	return err
}

// applied returns the applied versions in ascending order.
func (m *Migrator) applied(ctx context.Context) ([]int64, error) {
	q := m.db.Dialect().QuoteIdent
	rows, err := m.db.SQL().QueryContext(ctx, fmt.Sprintf("SELECT %s FROM %s ORDER BY 1", q("version"), q(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var vs []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		vs = append(vs, v)
	}
	return vs, rows.Err()
}

// Migrate applies pending migrations up to and including target (0: all),
// in version order. Each runs in its own transaction unless NoTransaction.
func (m *Migrator) Migrate(ctx context.Context, target int64) error {
	return m.withLock(ctx, func() error {
		done, err := m.applied(ctx)
		if err != nil {
			return err
		}
		for _, mig := range m.migrations {
			if target > 0 && mig.Version > target {
				break
			}
			if slices.Contains(done, mig.Version) {
				continue
			}
			if err := m.run(ctx, mig, true); err != nil {
				return err
			}
		}
		return nil
	})
}

// Rollback reverts the last steps applied migrations.
func (m *Migrator) Rollback(ctx context.Context, steps int) error {
	if steps < 1 {
		return fmt.Errorf("migrate: rollback steps must be at least 1")
	}
	return m.withLock(ctx, func() error {
		done, err := m.applied(ctx)
		if err != nil {
			return err
		}
		for i := len(done) - 1; i >= 0 && steps > 0; i, steps = i-1, steps-1 {
			mig, ok := m.find(done[i])
			if !ok {
				return fmt.Errorf("migrate: version %d is applied but has no migration in the code; cannot roll it back", done[i])
			}
			if err := m.run(ctx, mig, false); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *Migrator) find(v int64) (Migration, bool) {
	for _, mig := range m.migrations {
		if mig.Version == v {
			return mig, true
		}
	}
	return Migration{}, false
}

// Plan returns the SQL a migration runs in the given direction, without
// running it.
func (m *Migrator) Plan(mig Migration, up bool) ([]string, error) {
	b := &Builder{d: m.db.Dialect()}
	if up {
		mig.Up(b)
	} else if mig.Down != nil {
		mig.Down(b)
	} else {
		rec := &Builder{d: b.d}
		mig.Up(rec)
		if rec.err != nil {
			return nil, rec.err
		}
		for i := len(rec.ops) - 1; i >= 0; i-- {
			o := rec.ops[i]
			if o.reverse == nil {
				return nil, fmt.Errorf("migrate: %d %s is irreversible (%s); write a Down", mig.Version, mig.Name, o.desc)
			}
			o.reverse(b)
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("migrate: %d %s: %w", mig.Version, mig.Name, b.err)
	}
	var stmts []string
	for _, o := range b.ops {
		stmts = append(stmts, o.stmts...)
	}
	return stmts, nil
}

func (m *Migrator) run(ctx context.Context, mig Migration, up bool) error {
	stmts, err := m.Plan(mig, up)
	if err != nil {
		return err
	}
	q := m.db.Dialect().QuoteIdent
	record := fmt.Sprintf("INSERT INTO %s (%s) VALUES ($1)", q(table), q("version"))
	verb := "migrated"
	if !up {
		record = fmt.Sprintf("DELETE FROM %s WHERE %s = $1", q(table), q("version"))
		verb = "reverted"
	}
	start := time.Now()
	apply := func(db *orm.DB) error {
		for _, s := range stmts {
			if _, err := db.Exec(ctx, s); err != nil {
				return &Error{Version: mig.Version, Name: mig.Name, Statement: s, Err: err}
			}
		}
		_, err := db.Exec(ctx, record, mig.Version)
		return err
	}
	if mig.NoTransaction {
		err = apply(m.db)
	} else {
		err = m.db.Tx(ctx, apply)
	}
	if err != nil {
		return err
	}
	m.Log("%s %d %s (%s)", verb, mig.Version, mig.Name, time.Since(start).Round(time.Millisecond))
	return nil
}

// Error is a failed migration statement.
type Error struct {
	Version   int64
	Name      string
	Statement string
	Err       error
}

func (e *Error) Error() string {
	return fmt.Sprintf("migrate: %d %s failed: %v\n  statement: %s", e.Version, e.Name, e.Err, e.Statement)
}

func (e *Error) Unwrap() error { return e.Err }

// Status is one migration's state.
type Status struct {
	Version int64  `json:"version"`
	Name    string `json:"name"`
	Applied bool   `json:"applied"`
	// Missing is set for versions recorded in the database that have no
	// migration in the code (deleted or from another branch).
	Missing bool `json:"missing,omitempty"`
}

// Status lists every migration in the code and every applied version.
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	if err := m.ensureTable(ctx); err != nil {
		return nil, err
	}
	done, err := m.applied(ctx)
	if err != nil {
		return nil, err
	}
	var out []Status
	for _, mig := range m.migrations {
		out = append(out, Status{Version: mig.Version, Name: mig.Name, Applied: slices.Contains(done, mig.Version)})
	}
	for _, v := range done {
		if _, ok := m.find(v); !ok {
			out = append(out, Status{Version: v, Applied: true, Missing: true})
		}
	}
	slices.SortFunc(out, func(a, b Status) int { return cmpInt(a.Version, b.Version) })
	return out, nil
}

// Pending reports whether any migration in the code is not applied.
func (m *Migrator) Pending(ctx context.Context) (bool, error) {
	st, err := m.Status(ctx)
	if err != nil {
		return false, err
	}
	for _, s := range st {
		if !s.Applied {
			return true, nil
		}
	}
	return false, nil
}
