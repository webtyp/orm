package tests

import (
	"testing"

	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/storage/mem"
)

type indexedClient struct {
	ID       string
	TenantID string
	Rut      string
}

func (c *indexedClient) ModelName() string { return "client" }
func (c *indexedClient) Schema() []model.Field {
	return []model.Field{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}},
		{Name: "tenant_id", Type: model.Text()},
		{Name: "rut", Type: model.Text()},
	}
}
func (c *indexedClient) Indexes() []model.Index {
	return []model.Index{{Fields: []string{"tenant_id", "rut"}}}
}
func (c *indexedClient) Pointers() []any                { return []any{&c.ID, &c.TenantID, &c.Rut} }
func (c *indexedClient) IsNil() bool                    { return c == nil }
func (c *indexedClient) EncodeFields(model.FieldWriter) {}
func (c *indexedClient) DecodeFields(model.FieldReader) {}

func TestUnindexedReport(t *testing.T) {
	conn := mem.New()
	var reported []string
	db := orm.New(conn).WithUnindexedReport(func(table string, fields []string) {
		for _, f := range fields {
			reported = append(reported, table+"."+f)
		}
	})

	// Read by rut alone (not first column of index {tenant_id, rut}) -> reports.
	_ = db.Query(&indexedClient{}).Where("rut").Eq("11111111-1").ReadOne()
	if len(reported) != 1 || reported[0] != "client.rut" {
		t.Fatalf("expected [client.rut], got %v", reported)
	}

	// Read by tenant_id + rut -> covered, no report.
	reported = nil
	_ = db.Query(&indexedClient{}).Where("tenant_id").Eq("t1").Where("rut").Eq("11111111-1").ReadOne()
	if len(reported) != 0 {
		t.Fatalf("expected no report for tenant_id+rut, got %v", reported)
	}

	// Read by PK id -> covered, no report.
	_ = db.Query(&indexedClient{}).Where("id").Eq("c1").ReadOne()
	if len(reported) != 0 {
		t.Fatalf("expected no report for id, got %v", reported)
	}

	// ReadAll without Eq filter -> no report.
	_ = db.Query(&indexedClient{}).ReadAll(func() model.Model { return &indexedClient{} }, func(model.Model) {})
	if len(reported) != 0 {
		t.Fatalf("expected no report for ReadAll without Eq, got %v", reported)
	}

	// Inside Tx -> reports too.
	_ = db.Tx(func(tx *orm.DB) error {
		_ = tx.Query(&indexedClient{}).Where("rut").Eq("11111111-1").ReadOne()
		return nil
	})
	if len(reported) != 1 || reported[0] != "client.rut" {
		t.Fatalf("expected [client.rut] inside Tx, got %v", reported)
	}

	// Without report -> no panic.
	_ = orm.New(conn).Query(&indexedClient{}).Where("rut").Eq("11111111-1").ReadOne()
}
