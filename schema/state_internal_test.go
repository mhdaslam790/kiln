package schema

import "testing"

func TestStateDeleteSoftDeleted(t *testing.T) {
	s := NewState()
	if err := s.Apply(DeleteSoftDeleted{Table: "missing", Column: "deleted_at"}); err == nil {
		t.Error("purge on a missing table: no error")
	}
	var sc Schema
	sc.CreateTable("orders", func(t *Table) { t.ID("id"); t.SoftDelete() })
	sc.AlterTable("orders", func(a *AlterTable) { a.DropSoftDelete(PurgeDeleted) })
	for _, op := range sc.Ops {
		if err := s.Apply(op); err != nil {
			t.Fatalf("apply %T: %v", op, err)
		}
	}
	if _, ok := s.Tables["orders"]; !ok {
		t.Fatal("orders is gone")
	}
	for _, c := range s.Tables["orders"].Columns {
		if c.Name == "deleted_at" {
			t.Fatal("deleted_at is still there")
		}
	}
}

func TestDropSoftDeleteOps(t *testing.T) {
	var keep Schema
	keep.AlterTable("orders", func(a *AlterTable) { a.DropSoftDelete(KeepDeleted) })
	if len(keep.Ops) != 1 {
		t.Fatalf("KeepDeleted ops = %#v, want only the column drop", keep.Ops)
	}
	if d, ok := keep.Ops[0].(DropColumn); !ok || d.Name != "deleted_at" {
		t.Fatalf("KeepDeleted op = %#v", keep.Ops[0])
	}
	defer func() {
		if recover() == nil {
			t.Error("DropSoftDelete(0): no panic")
		}
	}()
	var none Schema
	none.AlterTable("orders", func(a *AlterTable) { a.DropSoftDelete(0) })
}
