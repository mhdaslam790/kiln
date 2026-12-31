package orm

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/mhdaslam790/kiln/internal/meta"
)

type planUser struct {
	ID   int64
	Name string
	Age  int
}

// A model read with several column sets in turn keeps a plan for each
// (before, only the latest, so each switch rebuilt it); past maxShapes the
// oldest is dropped.
func TestScanPlansPerShape(t *testing.T) {
	m := meta.MustOf(reflect.TypeOf(planUser{}))
	all, some := []string{"id", "name", "age"}, []string{"age", "name"}
	p1, p2 := planFor(m, all), planFor(m, some)
	if planFor(m, all) != p1 || planFor(m, some) != p2 || p1 == p2 {
		t.Fatal("alternating shapes rebuilt their plans")
	}
	for i := 0; i < maxShapes-1; i++ {
		planFor(m, []string{"id", fmt.Sprint("x", i)})
	}
	v, _ := scanPlans.Load(m)
	if plans := v.([]*scanPlan); len(plans) != maxShapes {
		t.Fatalf("%d plans kept, want %d", len(plans), maxShapes)
	}
	// all was added first, so it is the one dropped; some is still kept.
	if planFor(m, some) != p2 {
		t.Fatal("a kept shape was rebuilt")
	}
	if planFor(m, all) == p1 {
		t.Fatal("the oldest shape was kept past maxShapes")
	}
}
