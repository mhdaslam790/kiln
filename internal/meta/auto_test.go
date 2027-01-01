package meta

import (
	"reflect"
	"strings"
	"testing"
)

type autoOK struct {
	ID int64 `db:"id,auto"`
}

type autoKey struct {
	Code int64 `db:"code,primary,auto"`
}

type autoElsewhere struct {
	ID  int64
	Seq int `db:"seq,auto"`
}

// auto marks the auto-increment key; on another field it is refused.
func TestAutoOnlyOnKey(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(autoOK{}), reflect.TypeOf(autoKey{})} {
		if _, err := Of(typ); err != nil {
			t.Fatalf("%s: %v", typ.Name(), err)
		}
	}
	if _, err := Of(reflect.TypeOf(autoElsewhere{})); err == nil || !strings.Contains(err.Error(), "autoElsewhere.Seq: auto applies to the primary key") {
		t.Fatalf("auto on Seq: %v", err)
	}
}
