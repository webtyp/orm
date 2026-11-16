package orm

import (
	"webtyp.com/model"
	"webtyp.com/storage"
)

// withTextSearch adds the text_search column and its value to a write of the whole row (Create, Update) when m's
// table carries one (model.TextSearchFields): every write recomputes it from the row it writes.
func withTextSearch(m model.Model, columns []string, values []any) ([]string, []any) {
	schema := m.Schema()
	if len(model.TextSearchFields(schema)) == 0 {
		return columns, values
	}
	return append(columns, model.FieldTextSearch), append(values, model.TextSearchOf(schema, m.Pointers()))
}

// textSearchTouch is how an UpdateFields reaches text_search.
type textSearchTouch int

const (
	touchNone textSearchTouch = iota // no field it writes enters text_search
	touchAll                         // it writes every field that enters text_search: m has the whole value
	touchSome                        // it writes some of them: the others are read from the stored row
)

func textSearchTouchOf(schema []model.Field, fields []string) textSearchTouch {
	search := model.TextSearchFields(schema)
	written := 0
	for _, i := range search {
		for _, name := range fields {
			if name == schema[i].Name {
				written++
				break
			}
		}
	}
	switch {
	case written == 0:
		return touchNone
	case written == len(search):
		return touchAll
	default:
		return touchSome
	}
}

// rewriteThenUpdate runs an UpdateFields that writes some, not all, of the fields in text_search: in one transaction
// it first rewrites text_search of the rows conds match (new values from m, the rest from each row; first, because
// conds may name a column the update changes), then runs the update.
func (d *DB) rewriteThenUpdate(m model.Model, fields []string, q storage.Query) (storage.Result, error) {
	var result storage.Result
	err := d.Tx(func(tx *DB) error {
		if err := storage.RewriteTextSearch(tx.conn, m, fields, q.Conditions); err != nil {
			return err
		}
		plan, err := tx.conn.Compile(q, m)
		if err != nil {
			return err
		}
		result, err = tx.conn.Exec(plan.Query, plan.Args...)
		return err
	})
	return result, err
}
