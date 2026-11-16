package tests

import (
	"testing"

	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/storage"
	"webtyp.com/storage/mem"
)

// searchKind is a text kind that enters text_search (webtyp.com/input does this for Text, Phone, Email, Rut).
type searchKind struct{ model.Kind }

func (searchKind) SearchableText() {}

type person struct {
	ID, Name, Phone, Notes, Status string
}

func (p *person) ModelName() string { return "person" }
func (p *person) Schema() []model.Field {
	return []model.Field{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}},
		{Name: "name", Type: searchKind{model.Text()}},
		{Name: "phone", Type: searchKind{model.Text()}},
		{Name: "notes", Type: model.Text()},
		{Name: "status", Type: model.Text()},
	}
}
func (p *person) Pointers() []any                { return []any{&p.ID, &p.Name, &p.Phone, &p.Notes, &p.Status} }
func (p *person) IsNil() bool                    { return p == nil }
func (p *person) EncodeFields(model.FieldWriter) {}
func (p *person) DecodeFields(model.FieldReader) {}

// storedTextSearch reads the text_search column of row id straight from the connection.
func storedTextSearch(t *testing.T, db *orm.DB, id string) string {
	t.Helper()
	conn := db.RawConn()
	plan, err := conn.Compile(storage.Query{Action: storage.ActionReadOne, Table: "person", Columns: []string{model.FieldTextSearch}, Conditions: []storage.Condition{storage.Eq("id", id)}, Limit: 1}, &person{})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := conn.QueryRow(plan.Query, plan.Args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTextSearch_CreateWritesIt(t *testing.T) {
	db := orm.New(mem.New())
	if err := db.Create(&person{ID: "p1", Name: "Lucía Pérez", Phone: "+56 9 1234 5678", Notes: "Ficha 12"}); err != nil {
		t.Fatal(err)
	}
	if got := storedTextSearch(t, db, "p1"); got != "lucia perez 56912345678" {
		t.Errorf("text_search = %q, want %q", got, "lucia perez 56912345678")
	}
}

func TestTextSearch_PartialUpdateMixesStoredRow(t *testing.T) {
	db := orm.New(mem.New())
	if err := db.Create(&person{ID: "p1", Name: "Ana", Phone: "+56911111111"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateFields(&person{Phone: "+56922222222"}, []string{"phone"}, orm.Eq("id", "p1")); err != nil {
		t.Fatal(err)
	}
	if got := storedTextSearch(t, db, "p1"); got != "ana 56922222222" {
		t.Errorf("text_search = %q, want %q", got, "ana 56922222222")
	}
}

func TestTextSearch_UpdateOfOtherFieldsKeepsIt(t *testing.T) {
	db := orm.New(mem.New())
	if err := db.Create(&person{ID: "p1", Name: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateFields(&person{Status: "retired"}, []string{"status"}, orm.Eq("id", "p1")); err != nil {
		t.Fatal(err)
	}
	if got := storedTextSearch(t, db, "p1"); got != "ana" {
		t.Errorf("text_search = %q, want ana", got)
	}
}

func TestTextSearch_PartialUpdateWhoseConditionChanges(t *testing.T) {
	db := orm.New(mem.New())
	if err := db.Create(&person{ID: "p1", Name: "Ana", Phone: "+56911111111", Status: "new"}); err != nil {
		t.Fatal(err)
	}
	// the condition names status, which the same update changes: text_search is still rewritten
	if err := db.UpdateFields(&person{Name: "Bea", Status: "done"}, []string{"name", "status"}, orm.Eq("status", "new")); err != nil {
		t.Fatal(err)
	}
	if got := storedTextSearch(t, db, "p1"); got != "bea 56911111111" {
		t.Errorf("text_search = %q, want %q", got, "bea 56911111111")
	}
}

func TestTextSearch_FullUpdateWritesIt(t *testing.T) {
	db := orm.New(mem.New())
	if err := db.Create(&person{ID: "p1", Name: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(&person{ID: "p1", Name: "José Núñez"}, orm.Eq("id", "p1")); err != nil {
		t.Fatal(err)
	}
	if got := storedTextSearch(t, db, "p1"); got != "jose nunez" {
		t.Errorf("text_search = %q, want %q", got, "jose nunez")
	}
}
