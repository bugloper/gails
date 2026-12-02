package migrate

import (
	"fmt"
	"strings"

	"github.com/gails/gails/internal/naming"
	"github.com/gails/gails/orm/dialect"
)

// Builder records the schema operations of a migration. Up and Down
// functions call its methods; nothing runs until the migrator executes the
// recorded statements.
type Builder struct {
	d   dialect.Dialect
	ops []op
	err error
}

// op is one recorded operation: its SQL and, when it is reversible, the
// operation that undoes it.
type op struct {
	desc    string
	stmts   []string
	reverse func(b *Builder) // nil: irreversible
}

func (b *Builder) q(name string) string { return b.d.QuoteIdent(name) }

func (b *Builder) fail(err error) {
	if b.err == nil {
		b.err = err
	}
}

func (b *Builder) add(o op) { b.ops = append(b.ops, o) }

// CreateTable creates a table. Unless the definition says otherwise
// (t.UUIDPrimaryKey(), t.NoPrimaryKey()), it gets an auto-generated bigint
// "id" primary key. Columns are NOT NULL unless marked .Null().
//
//	b.CreateTable("posts", func(t *migrate.Table) {
//		t.References("users")
//		t.String("title").Limit(200)
//		t.Text("body")
//		t.Timestamps()
//	})
//
// Reversed by DropTable.
func (b *Builder) CreateTable(name string, fn func(t *Table)) {
	t := &Table{b: b, name: name, pk: "auto"}
	fn(t)
	var defs []string
	switch t.pk {
	case "auto":
		defs = append(defs, b.q("id")+" "+b.d.AutoIncrementPK())
	case "uuid":
		defs = append(defs, b.q("id")+" uuid PRIMARY KEY")
	}
	for _, c := range t.cols {
		defs = append(defs, c.sql())
	}
	if len(t.primaryKey) > 0 {
		defs = append(defs, "PRIMARY KEY ("+b.quoteList(t.primaryKey)+")")
	}
	stmts := []string{fmt.Sprintf("CREATE TABLE %s (\n  %s\n)", b.q(name), strings.Join(defs, ",\n  "))}
	stmts = append(stmts, t.indexStmts()...)
	b.add(op{desc: "create_table " + name, stmts: stmts, reverse: func(r *Builder) { r.DropTable(name) }})
}

// DropTable drops a table. It cannot be reversed automatically; write the
// CreateTable in Down.
func (b *Builder) DropTable(name string) {
	b.add(op{desc: "drop_table " + name, stmts: []string{"DROP TABLE " + b.q(name)}})
}

// AlterTable adds columns and indexes to an existing table, with the same
// column methods as CreateTable. Reversed by dropping them.
//
//	b.AlterTable("posts", func(t *migrate.Table) {
//		t.String("slug").Null().Unique()
//	})
func (b *Builder) AlterTable(name string, fn func(t *Table)) {
	t := &Table{b: b, name: name, alter: true}
	fn(t)
	if t.pk != "" || len(t.primaryKey) > 0 {
		b.fail(fmt.Errorf("migrate: AlterTable(%q) cannot change the primary key", name))
		return
	}
	var stmts []string
	for _, c := range t.cols {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", b.q(name), c.sql()))
	}
	stmts = append(stmts, t.indexStmts()...)
	cols := t.cols
	idx := t.indexes
	b.add(op{desc: "alter_table " + name, stmts: stmts, reverse: func(r *Builder) {
		for i := len(idx) - 1; i >= 0; i-- {
			r.RemoveIndex(idx[i].name)
		}
		for i := len(cols) - 1; i >= 0; i-- {
			r.RemoveColumn(name, cols[i].name)
		}
	}})
}

// RemoveColumn drops a column. Irreversible.
func (b *Builder) RemoveColumn(table, column string) {
	b.add(op{desc: "remove_column " + table + "." + column,
		stmts: []string{fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", b.q(table), b.q(column))}})
}

// RenameColumn renames a column.
func (b *Builder) RenameColumn(table, from, to string) {
	b.add(op{desc: "rename_column " + table + "." + from,
		stmts:   []string{fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", b.q(table), b.q(from), b.q(to))},
		reverse: func(r *Builder) { r.RenameColumn(table, to, from) }})
}

// RenameTable renames a table.
func (b *Builder) RenameTable(from, to string) {
	b.add(op{desc: "rename_table " + from,
		stmts:   []string{fmt.Sprintf("ALTER TABLE %s RENAME TO %s", b.q(from), b.q(to))},
		reverse: func(r *Builder) { r.RenameTable(to, from) }})
}

// ChangeColumnNull makes a column nullable (null true) or NOT NULL.
func (b *Builder) ChangeColumnNull(table, column string, null bool) {
	action := "SET NOT NULL"
	if null {
		action = "DROP NOT NULL"
	}
	b.add(op{desc: "change_column_null " + table + "." + column,
		stmts:   []string{fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s", b.q(table), b.q(column), action)},
		reverse: func(r *Builder) { r.ChangeColumnNull(table, column, !null) }})
}

// IndexOptions configures AddIndex.
type IndexOptions struct {
	Name         string // default: <table>_<cols>_idx (or _key when unique)
	Unique       bool
	Where        string // partial index predicate, raw SQL
	Concurrently bool   // requires Migration.NoTransaction
}

// AddIndex creates an index on table(columns...).
func (b *Builder) AddIndex(table string, columns []string, opts IndexOptions) {
	ix := index{table: table, columns: columns, opts: opts}
	ix.name = ix.defaultName()
	b.add(op{desc: "add_index " + ix.name, stmts: []string{ix.sql(b)},
		reverse: func(r *Builder) { r.RemoveIndex(ix.name) }})
}

// RemoveIndex drops an index by name. Irreversible.
func (b *Builder) RemoveIndex(name string) {
	b.add(op{desc: "remove_index " + name, stmts: []string{"DROP INDEX " + b.q(name)}})
}

// AddForeignKey adds a foreign key from table.column to toTable(id).
// onDelete is "" (no action), "CASCADE", "SET NULL" or "RESTRICT".
func (b *Builder) AddForeignKey(table, column, toTable, onDelete string) {
	name := table + "_" + column + "_fkey"
	clause, err := onDeleteClause(onDelete)
	if err != nil {
		b.fail(err)
		return
	}
	b.add(op{desc: "add_foreign_key " + name,
		stmts: []string{fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)%s",
			b.q(table), b.q(name), b.q(column), b.q(toTable), b.q("id"), clause)},
		reverse: func(r *Builder) {
			r.add(op{desc: "remove_foreign_key " + name,
				stmts: []string{fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", r.q(table), r.q(name))}})
		}})
}

// SQL runs raw SQL. Irreversible: put the inverse in Down.
func (b *Builder) SQL(stmt string) {
	b.add(op{desc: "sql", stmts: []string{stmt}})
}

func (b *Builder) quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = b.q(n)
	}
	return strings.Join(q, ", ")
}

func onDeleteClause(s string) (string, error) {
	switch strings.ToUpper(s) {
	case "":
		return "", nil
	case "CASCADE", "SET NULL", "RESTRICT", "NO ACTION":
		return " ON DELETE " + strings.ToUpper(s), nil
	}
	return "", fmt.Errorf("migrate: invalid ON DELETE action %q", s)
}

// --- tables and columns ---

// Table defines the columns and indexes of CreateTable and AlterTable.
type Table struct {
	b          *Builder
	name       string
	alter      bool
	pk         string // "auto", "uuid", "none" (CreateTable); "" in AlterTable
	primaryKey []string
	cols       []*ColumnDef
	indexes    []index
}

// UUIDPrimaryKey makes "id" a uuid primary key, generated by orm.Create
// (orm.UUIDModel).
func (t *Table) UUIDPrimaryKey() { t.pk = "uuid" }

// NoPrimaryKey omits the "id" column; use PrimaryKey for a composite key
// (join tables).
func (t *Table) NoPrimaryKey() { t.pk = "none" }

// PrimaryKey sets a composite primary key and omits "id".
func (t *Table) PrimaryKey(columns ...string) {
	t.pk = "none"
	t.primaryKey = columns
}

func (t *Table) column(name string, ct dialect.ColumnType) *ColumnDef {
	c := &ColumnDef{t: t, name: name, typ: ct}
	t.cols = append(t.cols, c)
	return c
}

func (t *Table) String(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "string"})
}
func (t *Table) Text(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "text"})
}
func (t *Table) Integer(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "integer"})
}
func (t *Table) BigInt(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "bigint"})
}
func (t *Table) Float(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "float"})
}

// Decimal is numeric(precision, scale); 0, 0 for unconstrained numeric.
func (t *Table) Decimal(name string, precision, scale int) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "decimal", Precision: precision, Scale: scale})
}
func (t *Table) Boolean(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "boolean"})
}
func (t *Table) Date(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "date"})
}
func (t *Table) DateTime(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "datetime"})
}
func (t *Table) UUID(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "uuid"})
}
func (t *Table) JSON(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "json"})
}
func (t *Table) JSONB(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "jsonb"})
}
func (t *Table) Binary(name string) *ColumnDef {
	return t.column(name, dialect.ColumnType{Kind: "binary"})
}

// References adds <singular>_id referencing table(id) with a foreign key
// and an index: t.References("users") adds user_id. Use .UUID() on the
// result when the target has a uuid key.
func (t *Table) References(table string) *ColumnDef {
	c := t.column(naming.Singularize(table)+"_id", dialect.ColumnType{Kind: "references"})
	c.refTable = table
	c.index = &index{}
	return c
}

// Timestamps adds created_at and updated_at, maintained by orm.Create and
// orm.Update.
func (t *Table) Timestamps() {
	t.DateTime("created_at")
	t.DateTime("updated_at")
}

// SoftDelete adds a nullable deleted_at (orm.SoftDelete).
func (t *Table) SoftDelete() { t.DateTime("deleted_at").Null().Index() }

// LockVersion adds lock_version for optimistic locking.
func (t *Table) LockVersion() { t.Integer("lock_version").Default("0") }

// Index adds an index on columns.
func (t *Table) Index(columns ...string) {
	t.indexes = append(t.indexes, index{table: t.name, columns: columns})
}

// Unique adds a unique index on columns.
func (t *Table) Unique(columns ...string) {
	t.indexes = append(t.indexes, index{table: t.name, columns: columns, opts: IndexOptions{Unique: true}})
}

func (t *Table) indexStmts() []string {
	for _, c := range t.cols {
		if c.index != nil {
			ix := *c.index
			ix.table, ix.columns = t.name, []string{c.name}
			t.indexes = append(t.indexes, ix)
		}
	}
	var out []string
	for i := range t.indexes {
		ix := &t.indexes[i]
		if ix.name == "" {
			ix.name = ix.defaultName()
		}
		out = append(out, ix.sql(t.b))
	}
	return out
}

// ColumnDef is a column being defined. Its methods chain.
type ColumnDef struct {
	t        *Table
	name     string
	typ      dialect.ColumnType
	null     bool
	def      *string
	refTable string
	onDelete string
	index    *index
}

// Null allows NULL. Columns are NOT NULL by default.
func (c *ColumnDef) Null() *ColumnDef { c.null = true; return c }

// Default sets a default, as a raw SQL expression: Default("0"),
// Default("'draft'"), Default("now()").
func (c *ColumnDef) Default(expr string) *ColumnDef { c.def = &expr; return c }

// Limit sets a string column's maximum length.
func (c *ColumnDef) Limit(n int) *ColumnDef { c.typ.Limit = n; return c }

// UUID makes a References column a uuid.
func (c *ColumnDef) UUID() *ColumnDef { c.typ.Kind = "uuid"; return c }

// Index adds an index on the column.
func (c *ColumnDef) Index() *ColumnDef { c.index = &index{}; return c }

// Unique adds a unique index on the column.
func (c *ColumnDef) Unique() *ColumnDef {
	c.index = &index{opts: IndexOptions{Unique: true}}
	return c
}

// References adds a foreign key to table(id).
func (c *ColumnDef) References(table string) *ColumnDef { c.refTable = table; return c }

// OnDelete sets the foreign key's ON DELETE action: "CASCADE", "SET NULL",
// "RESTRICT".
func (c *ColumnDef) OnDelete(action string) *ColumnDef { c.onDelete = action; return c }

func (c *ColumnDef) sql() string {
	b := c.t.b
	typ, err := b.d.ColumnType(c.typ)
	if err != nil {
		b.fail(err)
	}
	s := b.q(c.name) + " " + typ
	if !c.null {
		s += " NOT NULL"
	}
	if c.def != nil {
		s += " DEFAULT " + *c.def
	}
	if c.refTable != "" {
		clause, err := onDeleteClause(c.onDelete)
		if err != nil {
			b.fail(err)
		}
		s += " REFERENCES " + b.q(c.refTable) + " (" + b.q("id") + ")" + clause
	} else if c.onDelete != "" {
		b.fail(fmt.Errorf("migrate: column %q has OnDelete but no reference", c.name))
	}
	return s
}

type index struct {
	name    string
	table   string
	columns []string
	opts    IndexOptions
}

func (ix index) defaultName() string {
	if ix.opts.Name != "" {
		return ix.opts.Name
	}
	suffix := "_idx"
	if ix.opts.Unique {
		suffix = "_key"
	}
	return ix.table + "_" + strings.Join(ix.columns, "_") + suffix
}

func (ix index) sql(b *Builder) string {
	s := "CREATE "
	if ix.opts.Unique {
		s += "UNIQUE "
	}
	s += "INDEX "
	if ix.opts.Concurrently {
		s += "CONCURRENTLY "
	}
	s += b.q(ix.name) + " ON " + b.q(ix.table) + " (" + b.quoteList(ix.columns) + ")"
	if ix.opts.Where != "" {
		s += " WHERE " + ix.opts.Where
	}
	return s
}
