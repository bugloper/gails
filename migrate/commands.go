package migrate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"

	"github.com/gails/gails"
	"github.com/gails/gails/config"
	"github.com/gails/gails/orm"
)

// SchemaFile is where db:schema:dump writes and db:schema:load reads.
const SchemaFile = "db/schema.sql"

// Setup is what the db:* commands need from the app.
type Setup struct {
	Config     config.Config
	DB         *orm.DB
	Migrations []Migration
	// Models are compared with the live schema by db:check (the generated
	// models registry).
	Models []any
	// Seed fills the database for development (db/seeds). db:seed fails
	// when it is nil.
	Seed func(ctx context.Context, db *orm.DB) error
}

var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
)

// Commands returns the db:* commands for app.AddCommands.
func Commands(s Setup) []gails.Command {
	c := &commands{s}
	return []gails.Command{
		{Name: "db:create", Summary: "Create the database", Run: c.create},
		{Name: "db:drop", Summary: "Drop the database (-force-production to allow in production)", Run: c.drop},
		{Name: "db:migrate", Summary: "Apply pending migrations (-to VERSION)", Run: c.migrate},
		{Name: "db:rollback", Summary: "Revert migrations (-step N, default 1)", Run: c.rollback},
		{Name: "db:status", Summary: "List migrations and whether they are applied (-json)", Run: c.status},
		{Name: "db:seed", Summary: "Load seed data", Run: c.seed},
		{Name: "db:reset", Summary: "Drop, create, migrate and seed (not in production)", Run: c.reset},
		{Name: "db:check", Summary: "Compare models with the schema; fail on drift or pending migrations", Run: c.check},
		{Name: "db:schema:dump", Summary: "Write " + SchemaFile + " with pg_dump", Run: c.schemaDump},
		{Name: "db:schema:load", Summary: "Load " + SchemaFile + " into an empty database with psql", Run: c.schemaLoad},
	}
}

type commands struct{ s Setup }

func parseFlags(name string, args []string, define func(fs *flag.FlagSet)) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if define != nil {
		define(fs)
	}
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", gails.ErrUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: %s takes no arguments, got %q", gails.ErrUsage, name, fs.Args())
	}
	return nil
}

func (c *commands) migrator() (*Migrator, error) {
	m, err := New(c.s.DB, c.s.Migrations)
	if err != nil {
		return nil, err
	}
	m.Log = func(format string, args ...any) { fmt.Fprintf(stdout, format+"\n", args...) }
	return m, nil
}

// maintenance splits the database URL into the database name and a URL
// for the "postgres" maintenance database, where CREATE/DROP DATABASE run.
func (c *commands) maintenance() (name string, maint string, err error) {
	u, err := url.Parse(c.s.Config.Database.URL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", "", errors.New("migrate: db:create and db:drop need DATABASE_URL as a postgres:// URL")
	}
	name = strings.TrimPrefix(u.Path, "/")
	if name == "" {
		return "", "", errors.New("migrate: DATABASE_URL names no database")
	}
	u.Path = "/postgres"
	return name, u.String(), nil
}

func (c *commands) onMaintenance(ctx context.Context, stmt func(q func(string) string, name string) string) (string, error) {
	name, maint, err := c.maintenance()
	if err != nil {
		return "", err
	}
	db, err := orm.Open(config.Database{URL: maint, MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return "", err
	}
	defer db.Close()
	_, err = db.Exec(ctx, stmt(db.Dialect().QuoteIdent, name))
	return name, err
}

func (c *commands) create(ctx context.Context, args []string) error {
	if err := parseFlags("db:create", args, nil); err != nil {
		return err
	}
	name, err := c.onMaintenance(ctx, func(q func(string) string, name string) string {
		return "CREATE DATABASE " + q(name)
	})
	if err != nil {
		return fmt.Errorf("migrate: creating database %q: %w", name, err)
	}
	fmt.Fprintf(stdout, "created database %s\n", name)
	return nil
}

func (c *commands) drop(ctx context.Context, args []string) error {
	var force bool
	if err := parseFlags("db:drop", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&force, "force-production", false, "allow dropping the production database")
	}); err != nil {
		return err
	}
	if c.s.Config.Env == config.Production && !force {
		return errors.New("migrate: refusing to drop the production database; pass -force-production if you mean it")
	}
	return c.dropDB(ctx)
}

func (c *commands) dropDB(ctx context.Context) error {
	// Close the app's pool so its idle connections don't block the drop;
	// database/sql reconnects on next use.
	c.s.DB.SQL().SetMaxIdleConns(0)
	name, err := c.onMaintenance(ctx, func(q func(string) string, name string) string {
		return "DROP DATABASE IF EXISTS " + q(name)
	})
	c.s.DB.SQL().SetMaxIdleConns(c.s.Config.Database.MaxIdleConns)
	if err != nil {
		return fmt.Errorf("migrate: dropping database %q: %w", name, err)
	}
	fmt.Fprintf(stdout, "dropped database %s\n", name)
	return nil
}

func (c *commands) migrate(ctx context.Context, args []string) error {
	var to int64
	if err := parseFlags("db:migrate", args, func(fs *flag.FlagSet) {
		fs.Int64Var(&to, "to", 0, "migrate up to and including this version")
	}); err != nil {
		return err
	}
	m, err := c.migrator()
	if err != nil {
		return err
	}
	if err := m.Migrate(ctx, to); err != nil {
		return err
	}
	return c.dumpInDevelopment(ctx)
}

func (c *commands) rollback(ctx context.Context, args []string) error {
	step := 1
	if err := parseFlags("db:rollback", args, func(fs *flag.FlagSet) {
		fs.IntVar(&step, "step", 1, "number of migrations to revert")
	}); err != nil {
		return err
	}
	m, err := c.migrator()
	if err != nil {
		return err
	}
	if err := m.Rollback(ctx, step); err != nil {
		return err
	}
	return c.dumpInDevelopment(ctx)
}

func (c *commands) status(ctx context.Context, args []string) error {
	var asJSON bool
	if err := parseFlags("db:status", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print JSON")
	}); err != nil {
		return err
	}
	m, err := c.migrator()
	if err != nil {
		return err
	}
	st, err := m.Status(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		if st == nil {
			st = []Status{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "Status\tVersion\tName")
	for _, s := range st {
		state, name := "down", s.Name
		if s.Applied {
			state = "up"
		}
		if s.Missing {
			name = "*** NO MIGRATION IN CODE ***"
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\n", state, s.Version, name)
	}
	return tw.Flush()
}

func (c *commands) seed(ctx context.Context, args []string) error {
	if err := parseFlags("db:seed", args, nil); err != nil {
		return err
	}
	if c.s.Seed == nil {
		return errors.New("migrate: no seed function configured (migrate.Setup.Seed)")
	}
	if err := c.s.DB.Tx(ctx, func(tx *orm.DB) error { return c.s.Seed(ctx, tx) }); err != nil {
		return fmt.Errorf("migrate: seeding: %w", err)
	}
	fmt.Fprintln(stdout, "seeded")
	return nil
}

func (c *commands) reset(ctx context.Context, args []string) error {
	if err := parseFlags("db:reset", args, nil); err != nil {
		return err
	}
	if c.s.Config.Env == config.Production {
		return errors.New("migrate: db:reset is not allowed in production")
	}
	if err := c.dropDB(ctx); err != nil {
		return err
	}
	if err := c.create(ctx, nil); err != nil {
		return err
	}
	if err := c.migrate(ctx, nil); err != nil {
		return err
	}
	if c.s.Seed == nil {
		return nil
	}
	return c.seed(ctx, nil)
}

func (c *commands) check(ctx context.Context, args []string) error {
	if err := parseFlags("db:check", args, nil); err != nil {
		return err
	}
	m, err := c.migrator()
	if err != nil {
		return err
	}
	var problems []error
	st, err := m.Status(ctx)
	if err != nil {
		return err
	}
	for _, s := range st {
		switch {
		case !s.Applied:
			problems = append(problems, fmt.Errorf("migration %d %s is pending", s.Version, s.Name))
		case s.Missing:
			problems = append(problems, fmt.Errorf("version %d is applied but has no migration in the code", s.Version))
		}
	}
	if err := orm.Check(ctx, c.s.DB, c.s.Models...); err != nil {
		problems = append(problems, err)
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("db:check found drift:\n%w", err)
	}
	fmt.Fprintf(stdout, "schema matches %d models and %d migrations\n", len(c.s.Models), len(c.s.Migrations))
	return nil
}

func (c *commands) dumpInDevelopment(ctx context.Context) error {
	if c.s.Config.Env != config.Development {
		return nil
	}
	if _, err := exec.LookPath("pg_dump"); err != nil {
		fmt.Fprintf(stderr, "warning: pg_dump not found; %s not updated\n", SchemaFile)
		return nil
	}
	return c.dump(ctx)
}

func (c *commands) schemaDump(ctx context.Context, args []string) error {
	if err := parseFlags("db:schema:dump", args, nil); err != nil {
		return err
	}
	return c.dump(ctx)
}

// dump writes the schema with pg_dump, without the lines that change from
// machine to machine (tool versions, psql \restrict keys), followed by the
// applied versions so db:schema:load leaves the database migrated.
func (c *commands) dump(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "pg_dump", "--schema-only", "--no-owner", "--no-privileges", c.s.Config.Database.URL)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("migrate: pg_dump: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	var buf bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, `\restrict`) || strings.HasPrefix(line, `\unrestrict`) ||
			strings.HasPrefix(line, "-- Dumped from") || strings.HasPrefix(line, "-- Dumped by") {
			continue
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	m, err := c.migrator()
	if err != nil {
		return err
	}
	done, err := m.applied(ctx)
	if err != nil {
		return err
	}
	if len(done) > 0 {
		var schema string
		if err := c.s.DB.SQL().QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			return err
		}
		q := c.s.DB.Dialect().QuoteIdent
		fmt.Fprintf(&buf, "INSERT INTO %s (%s) VALUES\n", q(schema+"."+table), q("version"))
		for i, v := range done {
			sep := ",\n"
			if i == len(done)-1 {
				sep = ";\n"
			}
			fmt.Fprintf(&buf, "(%d)%s", v, sep)
		}
	}
	if err := os.MkdirAll("db", 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(SchemaFile, buf.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s\n", SchemaFile)
	return nil
}

func (c *commands) schemaLoad(ctx context.Context, args []string) error {
	if err := parseFlags("db:schema:load", args, nil); err != nil {
		return err
	}
	if _, err := os.Stat(SchemaFile); err != nil {
		return fmt.Errorf("migrate: %w (run db:migrate in development to create it)", err)
	}
	cmd := exec.CommandContext(ctx, "psql", "-q", "-v", "ON_ERROR_STOP=1", "-f", SchemaFile, c.s.Config.Database.URL)
	cmd.Stdout = io.Discard
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("migrate: loading %s: %v: %s", SchemaFile, err, strings.TrimSpace(errb.String()))
	}
	fmt.Fprintf(stdout, "loaded %s\n", SchemaFile)
	return nil
}
