package orm

import (
	"database/sql"
	"reflect"
	"testing"
	"time"
)

// saveTime and restore put back each kind of updated_at field.
func TestSavedTime(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	var s struct {
		T time.Time
		N sql.NullTime
		P *time.Time
		I int // not a time: nothing to save
	}
	s.T, s.N, s.P = t0, sql.NullTime{Time: t0, Valid: true}, &t0
	v := reflect.ValueOf(&s).Elem()
	saved := []savedTime{saveTime(v.Field(0)), saveTime(v.Field(1)), saveTime(v.Field(2)), saveTime(v.Field(3))}
	for i := 0; i < 3; i++ {
		setTime(v.Field(i), t1)
	}
	if !s.T.Equal(t1) || !s.N.Time.Equal(t1) || !s.P.Equal(t1) {
		t.Fatalf("setTime: %+v", s)
	}
	for i := range saved {
		saved[i].restore()
	}
	if !s.T.Equal(t0) || s.N != (sql.NullTime{Time: t0, Valid: true}) || s.P != &t0 {
		t.Fatalf("restore: %+v", s)
	}
}
