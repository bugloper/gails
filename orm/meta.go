package orm

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gails/gails/internal/naming"
)

type field struct {
	column    string
	goName    string
	index     []int
	typ       reflect.Type
	dbDefault bool // omitted from INSERT when zero, so the column default applies
}

type assocKind int

const (
	belongsTo assocKind = iota + 1
	hasOne
	hasMany
	manyToMany
)

func (k assocKind) String() string {
	return [...]string{"", "belongs_to", "has_one", "has_many", "many_to_many"}[k]
}

type assoc struct {
	name      string // Go field name
	kind      assocKind
	index     []int
	target    reflect.Type // element struct type
	many      bool         // slice field
	elemPtr   bool         // *T or []*T
	ownerKey  string       // column on the owner matched against targetKey
	targetKey string       // column on the target (or join table, for many_to_many)
	joinTable string
	joinKey   string // join-table column referencing the target
}

type meta struct {
	typ      reflect.Type
	table    string
	fields   []*field
	byColumn map[string]*field
	pk       *field
	created  *field
	updated  *field
	deleted  *field
	lock     *field
	assocs   map[string]*assoc
	scanFast bool // *T implements Scannable

	resolveOnce sync.Once
	resolveErr  error
	quoted      sync.Map // quotedKey → quoted column list, built once
}

// Tabler overrides the conventional table name.
type Tabler interface{ TableName() string }

var metas sync.Map // reflect.Type → *meta | error

var (
	timeType    = reflect.TypeFor[time.Time]()
	scannerType = reflect.TypeFor[sql.Scanner]()
	valuerType  = reflect.TypeFor[driver.Valuer]()
)

func metaFor[T any]() (*meta, error) { return metaOf(reflect.TypeFor[T]()) }

func metaOf(t reflect.Type) (*meta, error) {
	if v, ok := metas.Load(t); ok {
		if err, isErr := v.(error); isErr {
			return nil, err
		}
		return v.(*meta), nil
	}
	m, err := buildMeta(t)
	if err != nil {
		metas.Store(t, err)
		return nil, err
	}
	actual, _ := metas.LoadOrStore(t, m)
	if err, isErr := actual.(error); isErr {
		return nil, err
	}
	return actual.(*meta), nil
}

// quotedKey identifies a cached quoted column list.
type quotedKey struct {
	dialect   string
	qualified bool
}

func buildMeta(t reflect.Type) (*meta, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("orm: model %s must be a struct", t)
	}
	m := &meta{typ: t, byColumn: map[string]*field{}, assocs: map[string]*assoc{}}
	if tb, ok := reflect.Zero(t).Interface().(Tabler); ok {
		m.table = tb.TableName()
	} else {
		m.table = naming.Pluralize(naming.Snake(t.Name()))
	}
	for _, sf := range reflect.VisibleFields(t) {
		if !sf.IsExported() {
			continue
		}
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && !isColumnType(sf.Type) {
			continue // embedded struct: its fields are visited individually
		}
		if tag, ok := sf.Tag.Lookup("orm"); ok {
			a, err := parseAssoc(t, sf, tag)
			if err != nil {
				return nil, err
			}
			m.assocs[a.name] = a
			continue
		}
		name, opts, _ := strings.Cut(sf.Tag.Get("db"), ",")
		if name == "-" {
			continue
		}
		if !isColumnType(sf.Type) {
			return nil, fmt.Errorf("orm: %s.%s has type %s, which is not a column type; tag associations with `orm:\"has_many\"` (etc.) or skip the field with `db:\"-\"`", t.Name(), sf.Name, sf.Type)
		}
		if name == "" {
			name = naming.Snake(sf.Name)
		}
		if prev, dup := m.byColumn[name]; dup {
			return nil, fmt.Errorf("orm: %s: fields %s and %s both map to column %q", t.Name(), prev.goName, sf.Name, name)
		}
		f := &field{column: name, goName: sf.Name, index: sf.Index, typ: sf.Type, dbDefault: opts == "default"}
		m.fields = append(m.fields, f)
		m.byColumn[name] = f
		switch name {
		case "id":
			m.pk = f
		case "created_at":
			m.created = f
		case "updated_at":
			m.updated = f
		case "deleted_at":
			m.deleted = f
		case "lock_version":
			m.lock = f
		}
	}
	if m.pk == nil {
		return nil, fmt.Errorf("orm: model %s has no primary key; embed orm.Model or add an `ID` field", t.Name())
	}
	if m.deleted != nil && m.deleted.typ != reflect.TypeFor[*time.Time]() {
		return nil, fmt.Errorf("orm: %s.%s (deleted_at) must be *time.Time", t.Name(), m.deleted.goName)
	}
	if m.lock != nil && m.lock.typ.Kind() != reflect.Int && m.lock.typ.Kind() != reflect.Int64 && m.lock.typ.Kind() != reflect.Int32 {
		return nil, fmt.Errorf("orm: %s.%s (lock_version) must be an integer", t.Name(), m.lock.goName)
	}
	m.scanFast = reflect.PointerTo(t).Implements(reflect.TypeFor[Scannable]())
	if m.scanFast {
		if err := verifyScanner(m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// verifyScanner checks generated ORMScanTargets against the reflection
// metadata: every column must map to the same field. A mismatch means the
// model changed after code generation.
func verifyScanner(m *meta) error {
	v := reflect.New(m.typ)
	cols := m.columns()
	targets := make([]any, len(cols))
	stale := func(detail string) error {
		return fmt.Errorf("orm: generated code for %s is out of date (%s); run gails generate models", m.typ.Name(), detail)
	}
	if err := v.Interface().(Scannable).ORMScanTargets(cols, targets); err != nil {
		return stale(err.Error())
	}
	for i, c := range cols {
		want := v.Elem().FieldByIndex(m.byColumn[c].index).Addr()
		got := reflect.ValueOf(targets[i])
		if !got.IsValid() || got.Type() != want.Type() || got.Pointer() != want.Pointer() {
			return stale(fmt.Sprintf("column %q maps to a different field", c))
		}
	}
	return nil
}

func isColumnType(t reflect.Type) bool {
	if reflect.PointerTo(t).Implements(scannerType) || t.Implements(valuerType) {
		return true
	}
	if t.Kind() == reflect.Pointer {
		return isColumnType(t.Elem())
	}
	if t == timeType {
		return true
	}
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Uint8
	}
	return false
}

func parseAssoc(owner reflect.Type, sf reflect.StructField, tag string) (*assoc, error) {
	parts := strings.Split(tag, ",")
	a := &assoc{name: sf.Name, index: sf.Index}
	switch parts[0] {
	case "belongs_to":
		a.kind = belongsTo
	case "has_one":
		a.kind = hasOne
	case "has_many":
		a.kind = hasMany
	case "many_to_many":
		a.kind = manyToMany
	default:
		return nil, fmt.Errorf("orm: %s.%s: unknown association %q (want belongs_to, has_one, has_many or many_to_many)", owner.Name(), sf.Name, parts[0])
	}
	opts := map[string]string{}
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if !ok || v == "" {
			return nil, fmt.Errorf("orm: %s.%s: malformed option %q", owner.Name(), sf.Name, p)
		}
		opts[k] = v
	}
	ft := sf.Type
	if ft.Kind() == reflect.Slice {
		a.many = true
		ft = ft.Elem()
	}
	if ft.Kind() == reflect.Pointer {
		a.elemPtr = true
		ft = ft.Elem()
	}
	if ft.Kind() != reflect.Struct {
		return nil, fmt.Errorf("orm: %s.%s: association field must be a struct, pointer or slice of them", owner.Name(), sf.Name)
	}
	a.target = ft
	if (a.kind == hasMany || a.kind == manyToMany) != a.many {
		return nil, fmt.Errorf("orm: %s.%s: %s needs a %s field", owner.Name(), sf.Name, a.kind, map[bool]string{true: "slice", false: "non-slice"}[a.kind == hasMany || a.kind == manyToMany])
	}
	ownerSnake := naming.Snake(owner.Name())
	targetSnake := naming.Snake(ft.Name())
	switch a.kind {
	case belongsTo:
		a.ownerKey = or(opts["fk"], naming.Snake(sf.Name)+"_id")
		a.targetKey = or(opts["pk"], "id")
	case hasOne, hasMany:
		a.ownerKey = or(opts["pk"], "id")
		a.targetKey = or(opts["fk"], ownerSnake+"_id")
	case manyToMany:
		tables := []string{naming.Pluralize(ownerSnake), naming.Pluralize(targetSnake)}
		sort.Strings(tables)
		a.ownerKey = "id"
		a.joinTable = or(opts["join"], tables[0]+"_"+tables[1])
		a.targetKey = or(opts["fk"], ownerSnake+"_id")
		a.joinKey = or(opts["target_fk"], targetSnake+"_id")
	}
	return a, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// resolve checks that association keys exist, once both sides' metadata can
// be built (associations may be mutually recursive).
func (m *meta) resolve() error {
	m.resolveOnce.Do(func() {
		for _, a := range m.assocs {
			tm, err := metaOf(a.target)
			if err != nil {
				m.resolveErr = err
				return
			}
			check := func(mm *meta, col, side string) {
				if m.resolveErr == nil && mm.byColumn[col] == nil {
					m.resolveErr = fmt.Errorf("orm: %s.%s (%s): %s %s has no column %q; set it with fk=", m.typ.Name(), a.name, a.kind, side, mm.typ.Name(), col)
				}
			}
			switch a.kind {
			case belongsTo:
				check(m, a.ownerKey, "owner")
				check(tm, a.targetKey, "target")
			case hasOne, hasMany:
				check(m, a.ownerKey, "owner")
				check(tm, a.targetKey, "target")
			case manyToMany:
				check(m, a.ownerKey, "owner")
				check(tm, "id", "target")
			}
		}
	})
	return m.resolveErr
}

func (m *meta) assoc(name string) (*assoc, *meta, error) {
	if err := m.resolve(); err != nil {
		return nil, nil, err
	}
	a, ok := m.assocs[name]
	if !ok {
		names := make([]string, 0, len(m.assocs))
		for n := range m.assocs {
			names = append(names, n)
		}
		sort.Strings(names)
		return nil, nil, fmt.Errorf("orm: %s has no association %q (has: %s)", m.typ.Name(), name, strings.Join(names, ", "))
	}
	tm, _ := metaOf(a.target)
	return a, tm, nil
}

// columns returns the column names in field order.
func (m *meta) columns() []string {
	out := make([]string, len(m.fields))
	for i, f := range m.fields {
		out[i] = f.column
	}
	return out
}

// Register builds and checks the metadata of model types up front, so
// mistakes in tags or associations fail at boot rather than on first query.
// Pass pointers or values: orm.Register(models.User{}, models.Post{}).
func Register(models ...any) error {
	for _, v := range models {
		t := reflect.TypeOf(v)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		m, err := metaOf(t)
		if err != nil {
			return err
		}
		if err := m.resolve(); err != nil {
			return err
		}
	}
	return nil
}
