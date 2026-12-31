package meta

import (
	"reflect"
	"testing"
)

type foldModel struct {
	ID       int64
	UserName string `db:"userName"`
	Other    string `db:"username_x"`
	Exact    string `db:"MixedCase"`
	Twin     string `db:"mixedcase"`
}

// Column names match case-insensitively (a mixed-case tag finds the name
// PostgreSQL folds to lower case); an exact match wins over a folded one.
func TestFieldCaseFold(t *testing.T) {
	m := MustOf(reflect.TypeOf(foldModel{}))
	for name, want := range map[string]string{
		"userName": "UserName", "username": "UserName", "USERNAME": "UserName",
		"MixedCase": "Exact", "mixedcase": "Twin", "MIXEDCASE": "Exact",
	} {
		if f := m.Field(name); f == nil || f.Name != want {
			t.Errorf("Field(%q) = %v, want %s", name, f, want)
		}
	}
	if f := m.Field("user_name"); f != nil {
		t.Errorf("Field(user_name) = %s, want none", f.Name)
	}
}
