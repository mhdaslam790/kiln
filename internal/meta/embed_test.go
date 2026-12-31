package meta

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type embInner struct {
	ID   int64
	Name string
}

type embBase struct{ Note string }

// embOuter: unexported embeds are flattened; the outer ID hides the
// embedded one, and Label hides the embedded "name" column after the
// outer Name (column "other") has taken the field name.
type embOuter struct {
	embInner
	embBase
	ID    int64
	Label string `db:"name"`
	Name  string `db:"other"`
}

// embOuterFirst declares the outer fields first.
type embOuterFirst struct {
	ID   int64
	Name string
	embInner
}

type embTwinA struct{ Name string }
type embTwinB struct{ Name string }
type embAmbiguous struct {
	ID int64
	embTwinA
	embTwinB
}

type embPointer struct {
	ID int64
	*embInner
}

func TestEmbeddedFields(t *testing.T) {
	cols := func(m *Model) string {
		var s []string
		for _, f := range m.Fields {
			s = append(s, f.Column+"="+f.Name+fmt.Sprint(f.Index))
		}
		return strings.Join(s, " ")
	}
	m, err := Of(reflect.TypeOf(embOuter{}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cols(m), "note=Note[1 0] id=ID[2] name=Label[3] other=Name[4]"; got != want {
		t.Fatalf("embOuter fields %s, want %s", got, want)
	}
	if len(m.PKs) != 1 || m.PKs[0].Name != "ID" || len(m.PKs[0].Index) != 1 || m.Field("Name").Column != "other" {
		t.Fatalf("embOuter PK %+v, Name %+v", m.PKs, m.Field("Name"))
	}

	m, err = Of(reflect.TypeOf(embOuterFirst{}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cols(m), "id=ID[0] name=Name[1]"; got != want || len(m.PKs) != 1 {
		t.Fatalf("embOuterFirst fields %s, want %s (PKs %d)", got, want, len(m.PKs))
	}

	if _, err := Of(reflect.TypeOf(embAmbiguous{})); err == nil || !strings.Contains(err.Error(), `both map to column "name"`) {
		t.Fatalf("same-depth twins: %v", err)
	}
	if _, err := Of(reflect.TypeOf(embPointer{})); err == nil || !strings.Contains(err.Error(), "embedded *embInner is not supported") {
		t.Fatalf("pointer embed: %v", err)
	}
}
