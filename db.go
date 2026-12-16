package orm

import (
	"webtyp.com/fmt"
	"webtyp.com/model"
	"webtyp.com/storage"
)

const opEq = "="

// DB represents an ergonomic handle over a storage backend (a storage.Conn). Consumers instantiate
// it via New(). This type owns no contract — storage.Conn is the contract; DB is the fluent layer
// on top of it (see docs/ARQUITECTURE.md).
type DB struct {
	conn      storage.Conn
	unindexed func(table string, fields []string)
}

// New wraps a storage.Conn (a backend's Executor+Compiler pair, e.g. sqlt.Open(dsn) or mem.New())
// in the ergonomic DB handle. One argument, not two: storage.Conn already unifies Executor+Compiler
// so an Executor from one backend can never be paired with a Compiler from another.
func New(conn storage.Conn) *DB {
	return &DB{conn: conn}
}

// WithUnindexedReport returns a shallow copy of d that calls report when a read filters by Eq columns
// none of which is the first column of the primary key, a unique field, or a declared model.Index.
func (d *DB) WithUnindexedReport(report func(table string, fields []string)) *DB {
	cp := *d
	cp.unindexed = report
	return &cp
}

func (d *DB) checkUnindexed(m model.Model, conds []storage.Condition) {
	if d.unindexed == nil || m == nil {
		return
	}
	var eqCols []string
	for _, c := range conds {
		if c.Operator() != opEq {
			continue
		}
		col := c.Field()
		if col == model.FieldTextSearch {
			continue
		}
		eqCols = append(eqCols, col)
	}
	if len(eqCols) == 0 {
		return
	}
	for _, col := range eqCols {
		if isIndexedFirstColumn(m, col) {
			return
		}
	}
	d.unindexed(m.ModelName(), eqCols)
}

func isIndexedFirstColumn(m model.Model, col string) bool {
	pkFound := false
	for _, f := range m.Schema() {
		if f.IsPK() && !pkFound {
			pkFound = true
			if f.Name == col {
				return true
			}
		}
		if f.IsUnique() && f.Name == col {
			return true
		}
	}
	if indexed, ok := m.(model.Indexed); ok {
		for _, ix := range indexed.Indexes() {
			if len(ix.Fields) > 0 && ix.Fields[0] == col {
				return true
			}
		}
	}
	return false
}

// Create inserts a new model into the database.
func (d *DB) Create(m model.Model) error {
	if err := validateQuery(storage.ActionCreate, m); err != nil {
		return err
	}
	schema := m.Schema()
	ptrs := m.Pointers()
	allValues := model.ReadValues(schema, ptrs)
	var columns []string
	var values []any
	for i, f := range schema {
		// Skip autoincrement PK fields with zero value — let the DB assign them.
		if f.IsPK() && f.IsAutoInc() {
			if v, ok := allValues[i].(int); ok && v == 0 {
				continue
			}
		}
		// A zero value on an OmitEmpty field is left out of the INSERT entirely, so the
		// database applies its own default — NULL for a nullable column. That is the
		// only way to store NULL in a UNIQUE column, where "" would collide and NULL is
		// the value a unique index allows to repeat.
		if f.OmitEmpty && !f.IsPK() && isZeroValue(allValues[i]) {
			continue
		}
		columns = append(columns, f.Name)
		values = append(values, allValues[i])
	}
	columns, values = withTextSearch(m, columns, values)
	q := storage.Query{
		Action:  storage.ActionCreate,
		Table:   m.ModelName(),
		Columns: columns,
		Values:  values,
	}
	plan, err := d.conn.Compile(q, m)
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(plan.Query, plan.Args...)
	return err
}

func isZeroValue(v any) bool {
	switch x := v.(type) {
	case string:
		return x == ""
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	case bool:
		return !x
	case []byte:
		return len(x) == 0
	case nil:
		return true
	}
	return false
}

// UpdateFields updates ONLY the named columns, leaving every other column of
// the matched rows untouched. It is the PATCH counterpart of Update, which
// writes the whole schema and therefore overwrites columns the caller never
// meant to touch — a lost update whenever anyone else changed one of them in
// the meantime.
//
// fields holds Schema() field names. Order is irrelevant; duplicates are
// rejected. An empty fields slice is an error, not a silent no-op: a caller
// that computed an empty change set has a bug, and a no-op UPDATE would hide
// it.
//
// At least one Condition is required, same as Update — there is no variadic
// fallback, which is what makes an accidental whole-table UPDATE a
// compile-time error rather than a production incident.
func (d *DB) UpdateFields(m model.Model, fields []string, cond storage.Condition, rest ...storage.Condition) error {
	_, err := d.updateFields(m, fields, cond, rest...)
	return err
}

func (d *DB) updateFields(m model.Model, fields []string, cond storage.Condition, rest ...storage.Condition) (storage.Result, error) {
	if err := validateQuery(storage.ActionUpdate, m); err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, fmt.Err("orm: UpdateFields requires at least one field")
	}

	schema := m.Schema()

	// Validate the caller's field list first, in one pass per name: every name
	// must exist in the schema and must not repeat. Nested loops rather than a
	// set — a map would pull TinyGo's hashing machinery in, and a schema holds
	// tens of fields, so the scan is free.
	for i, name := range fields {
		known := false
		for _, f := range schema {
			if f.Name == name {
				known = true
				break
			}
		}
		if !known {
			return nil, fmt.Errf("orm: UpdateFields: unknown field %q", name)
		}
		for _, prev := range fields[:i] {
			if prev == name {
				return nil, fmt.Errf("orm: UpdateFields: duplicate field %q", name)
			}
		}
	}

	// Build in SCHEMA order, not in the caller's order, so columns and values
	// line up with what Update would have produced for the same row.
	allValues := model.ReadValues(schema, m.Pointers())
	columns := make([]string, 0, len(fields))
	values := make([]any, 0, len(fields))
	for i, f := range schema {
		for _, name := range fields {
			if f.Name == name {
				v := allValues[i]
				if f.OmitEmpty && !f.IsPK() && isZeroValue(v) {
					v = nil // same rule as Create and Update: empty OmitEmpty is NULL
				}
				columns = append(columns, f.Name)
				values = append(values, v)
				break
			}
		}
	}

	touch := textSearchTouchOf(schema, fields)
	if touch == touchAll {
		columns, values = withTextSearch(m, columns, values)
	}
	conds := append([]storage.Condition{cond}, rest...)
	q := storage.Query{
		Action:     storage.ActionUpdate,
		Table:      m.ModelName(),
		Columns:    columns,
		Values:     values,
		Conditions: conds,
	}
	if touch == touchSome {
		return d.rewriteThenUpdate(m, fields, q)
	}
	plan, err := d.conn.Compile(q, m)
	if err != nil {
		return nil, err
	}
	return d.conn.Exec(plan.Query, plan.Args...)
}

// Update modifies an existing row. At least one Condition is required.
// Providing zero conditions is a compile-time error — there is no variadic
// fallback — preventing accidental full-table UPDATE statements.
func (d *DB) Update(m model.Model, cond storage.Condition, rest ...storage.Condition) error {
	if err := validateQuery(storage.ActionUpdate, m); err != nil {
		return err
	}
	conds := append([]storage.Condition{cond}, rest...)
	schema := m.Schema()
	columns := make([]string, len(schema))
	for i, f := range schema {
		columns[i] = f.Name
	}
	values := model.ReadValues(schema, m.Pointers())
	for i, f := range schema {
		// Same rule as Create: an empty OmitEmpty field is NULL, never "" — otherwise the second row with an
		// empty value collides in a UNIQUE column the moment any update rewrites it.
		if f.OmitEmpty && !f.IsPK() && isZeroValue(values[i]) {
			values[i] = nil
		}
	}
	columns, values = withTextSearch(m, columns, values)
	q := storage.Query{
		Action:     storage.ActionUpdate,
		Table:      m.ModelName(),
		Columns:    columns,
		Values:     values,
		Conditions: conds,
	}
	plan, err := d.conn.Compile(q, m)
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(plan.Query, plan.Args...)
	return err
}

// Delete deletes a model from the database.
// At least one Condition is required. Providing zero conditions is a compile-time
// error, preventing accidental full-table DELETE statements.
func (d *DB) Delete(m model.Model, cond storage.Condition, rest ...storage.Condition) error {
	if err := validateQuery(storage.ActionDelete, m); err != nil {
		return err
	}
	conds := append([]storage.Condition{cond}, rest...)
	q := storage.Query{
		Action:     storage.ActionDelete,
		Table:      m.ModelName(),
		Conditions: conds,
	}
	plan, err := d.conn.Compile(q, m)
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(plan.Query, plan.Args...)
	return err
}

// Query creates a new QB instance.
func (d *DB) Query(m model.Model) *QB {
	return &QB{db: d, model: m}
}

// Close closes the underlying connection.
func (d *DB) Close() error {
	return d.conn.Close()
}

// RawConn returns the underlying storage.Conn. Renamed from RawExecutor: what's underneath is a
// full Conn (Executor+Compiler), not just an Executor.
func (d *DB) RawConn() storage.Conn {
	return d.conn
}
