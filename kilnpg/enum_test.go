package kilnpg

import (
	"slices"
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

func TestCreateEnum(t *testing.T) {
	s := &schema.Schema{}
	CreateEnum(s, "farming_log_status", []string{"success", "failed", "it's skipped"})
	want := `CREATE TYPE "farming_log_status" AS ENUM ('success', 'failed', 'it''s skipped')`
	if len(s.Ops) != 1 || s.Ops[0].(schema.Exec).SQL != want {
		t.Fatalf("ops = %#v, want %s", s.Ops, want)
	}
	// kiln diff and erd read the statement back as an enum.
	st, err := schema.Replay(func(s *schema.Schema) {
		CreateEnum(s, "farming_log_status", []string{"success", "failed"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Enums["farming_log_status"]; !slices.Equal(got, []string{"success", "failed"}) {
		t.Fatalf("replayed enum = %q", got)
	}
}
