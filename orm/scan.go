package orm

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"github.com/mhdaslam790/kiln/internal/meta"
)

var (
	scannerType = reflect.TypeOf((*sql.Scanner)(nil)).Elem()

	afterFinderType = reflect.TypeOf((*AfterFinder)(nil)).Elem()
)

// structScanner scans rows into structs of one model. The per-column plan
// and the NULL-safe holders are built once per result set and reused for
// every row, so scanning allocates little beyond the values themselves.
type structScanner struct {
	plan  *scanPlan
	cols  []colPlan
	dests []any
}

type scanKind uint8

const (
	skSkip   scanKind = iota // unknown column
	skDirect                 // pointer or sql.Scanner field: scan into the field
	skJSON                   // JSON-encoded field
	skBytes                  // []byte and named byte slices (json.RawMessage, ...)
	skString                 // NULL-safe holders for common kinds
	skInt
	skUint
	skFloat
	skBool
	skTime
	skTimePtr // *time.Time
	skGeneric // anything else: scan through **T
	skFast    // plain field written in place by a fastDest
)

type colPlan struct {
	f      *meta.Field
	kind   scanKind
	holder any           // reused destination for non-direct kinds
	ptr    reflect.Value // skGeneric: the **T holder
	off    uintptr       // skFast: field offset in the struct
	fast   fastDest      // skFast: the scanner's destination
}

var (
	timeType    = reflect.TypeOf(time.Time{})
	timePtrType = reflect.PointerTo(timeType)
)

// scanPlan is the column layout of one result shape for a model. It is
// computed once and cached; scanners built from it are pooled, so a query
// whose columns match the previous one allocates no scanner at all.
type scanPlan struct {
	names []string
	cols  []colPlan // holder and ptr unset: they belong to each scanner
	pool  sync.Pool
}

// scanPlans keeps, per model, the plans of the last shapes added (newest
// first), so a model read with a few column sets in turn (FindAll and a
// Select of some fields) does not rebuild a plan at each switch. The list
// is replaced, never changed, so readers need no lock; two goroutines
// adding a shape at once may lose one, which is only rebuilt later.
var scanPlans sync.Map // *meta.Model -> []*scanPlan

// maxShapes is how many shapes are kept per model.
const maxShapes = 8

func newStructScanner(rows *sql.Rows, m *meta.Model) (*structScanner, error) {
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	p := planFor(m, names)
	if sc, ok := p.pool.Get().(*structScanner); ok {
		return sc, nil
	}
	return p.newScanner(), nil
}

func planFor(m *meta.Model, names []string) *scanPlan {
	v, _ := scanPlans.Load(m)
	plans, _ := v.([]*scanPlan)
	for _, p := range plans {
		if equalNames(p.names, names) {
			return p
		}
	}
	p := buildPlan(m, names)
	keep := plans[:min(len(plans), maxShapes-1)]
	scanPlans.Store(m, append([]*scanPlan{p}, keep...))
	return p
}

func equalNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func buildPlan(m *meta.Model, names []string) *scanPlan {
	p := &scanPlan{names: append([]string(nil), names...), cols: make([]colPlan, len(names))}
	var seen map[*meta.Field]bool // fields already filled by an earlier column
	for i, n := range names {
		f := m.Field(n)
		if f != nil && len(names) > 1 {
			// A join can return a column name twice (SELECT posts.*, users.*):
			// the first one fills the field, as the main table comes first.
			if seen == nil {
				seen = make(map[*meta.Field]bool, len(names))
			}
			if seen[f] {
				f = nil
			} else {
				seen[f] = true
			}
		}
		c := colPlan{f: f}
		switch {
		case f == nil:
			c.kind = skSkip
		case f.JSON:
			c.kind = skJSON
		case newFastDest(f.Type) != nil && fastOK(m, f, &c):
			c.kind = skFast
		case f.Type == timePtrType:
			c.kind = skTimePtr
		case f.Type.Kind() == reflect.Pointer || reflect.PointerTo(f.Type).Implements(scannerType):
			c.kind = skDirect
		case f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Uint8:
			c.kind = skBytes
		case f.Type == timeType:
			c.kind = skTime
		default:
			switch f.Type.Kind() {
			case reflect.String:
				c.kind = skString
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				c.kind = skInt
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				c.kind = skUint
			case reflect.Float32, reflect.Float64:
				c.kind = skFloat
			case reflect.Bool:
				c.kind = skBool
			default:
				c.kind = skGeneric
			}
		}
		p.cols[i] = c
	}
	return p
}

// newScanner allocates the per-scanner holders for the plan.
func (p *scanPlan) newScanner() *structScanner {
	s := &structScanner{plan: p, cols: make([]colPlan, len(p.cols)), dests: make([]any, len(p.cols))}
	copy(s.cols, p.cols)
	for i := range s.cols {
		c := &s.cols[i]
		switch c.kind {
		case skSkip:
			c.holder = new(any)
		case skJSON:
			c.holder = new([]byte)
		case skBytes:
			c.holder = new(nullBytes)
		case skTime, skTimePtr:
			c.holder = new(nullTime)
		case skString:
			c.holder = new(sql.NullString)
		case skInt:
			c.holder = new(sql.NullInt64)
		case skUint:
			c.holder = new(nullUint)
		case skFloat:
			c.holder = new(sql.NullFloat64)
		case skBool:
			c.holder = new(sql.NullBool)
		case skGeneric:
			c.ptr = reflect.New(reflect.PointerTo(c.f.Type))
			c.holder = c.ptr.Interface()
		case skFast:
			c.fast = newFastDest(c.f.Type)
			c.holder = c.fast
		}
		s.dests[i] = c.holder
	}
	return s
}

// release clears the scanner (so pooled scanners keep no row data or
// pointers into the caller's structs alive) and returns it to the pool.
func (s *structScanner) release() {
	for i := range s.cols {
		c := &s.cols[i]
		switch h := c.holder.(type) {
		case *any:
			*h = nil
		case *[]byte:
			*h = nil
		case *sql.NullString:
			*h = sql.NullString{}
		case *nullTime:
			*h = nullTime{}
		case *nullUint:
			*h = nullUint{}
		case *nullBytes:
			*h = nullBytes{}
		}
		if c.kind == skDirect {
			s.dests[i] = nil
		}
		if c.kind == skFast {
			c.fast.set(nil)
		}
		if c.kind == skGeneric {
			c.ptr.Elem().SetZero()
		}
	}
	s.plan.pool.Put(s)
}

// scan reads the current row into dst (an addressable struct value).
func (s *structScanner) scan(rows *sql.Rows, dst reflect.Value) error {
	base := dst.Addr().UnsafePointer()
	for i := range s.cols {
		switch c := &s.cols[i]; c.kind {
		case skDirect:
			s.dests[i] = dst.FieldByIndex(c.f.Index).Addr().Interface()
		case skFast:
			c.fast.set(unsafe.Add(base, c.off))
		}
	}
	if err := rows.Scan(s.dests...); err != nil {
		return err
	}
	for i := range s.cols {
		c := &s.cols[i]
		if c.kind == skSkip || c.kind == skDirect || c.kind == skFast {
			continue
		}
		target := dst.FieldByIndex(c.f.Index)
		switch c.kind {
		case skJSON:
			raw := c.holder.(*[]byte)
			if j := bytes.TrimSpace(*raw); len(j) == 0 || string(j) == "null" {
				target.SetZero()
			} else if err := json.Unmarshal(*raw, target.Addr().Interface()); err != nil {
				return fmt.Errorf("orm: column %s: %w", c.f.Column, err)
			}
		case skBytes:
			if h := c.holder.(*nullBytes); !h.valid {
				target.SetZero()
			} else {
				target.Set(reflect.ValueOf(h.b).Convert(c.f.Type))
			}
		case skString:
			target.SetString(c.holder.(*sql.NullString).String)
		case skInt:
			v := c.holder.(*sql.NullInt64).Int64
			if target.OverflowInt(v) {
				return fmt.Errorf("orm: column %s: value %d overflows %s", c.f.Column, v, c.f.Type)
			}
			target.SetInt(v)
		case skUint:
			h := c.holder.(*nullUint)
			if h.neg != 0 {
				return fmt.Errorf("orm: column %s: value %d overflows %s", c.f.Column, h.neg, c.f.Type)
			}
			if target.OverflowUint(h.u) {
				return fmt.Errorf("orm: column %s: value %d overflows %s", c.f.Column, h.u, c.f.Type)
			}
			target.SetUint(h.u)
		case skFloat:
			target.SetFloat(c.holder.(*sql.NullFloat64).Float64)
		case skBool:
			target.SetBool(c.holder.(*sql.NullBool).Bool)
		case skTime:
			// Assign through a typed pointer: reflect.ValueOf(time) would
			// allocate for every row.
			*(target.Addr().Interface().(*time.Time)) = c.holder.(*nullTime).Time
		case skTimePtr:
			p := target.Addr().Interface().(**time.Time)
			if h := c.holder.(*nullTime); h.Valid {
				t := h.Time
				*p = &t
			} else {
				*p = nil
			}
		case skGeneric:
			if p := c.ptr.Elem(); !p.IsNil() {
				target.Set(p.Elem())
			} else {
				target.SetZero()
			}
		}
	}
	return nil
}

// scanModels reads every row into a new slice of the model's struct type,
// without hooks, and closes rows.
func scanModels(rows *sql.Rows, m *meta.Model) (reflect.Value, error) {
	defer rows.Close()
	out := reflect.MakeSlice(reflect.SliceOf(m.Type), 0, 8)
	sc, err := newStructScanner(rows, m)
	if err != nil {
		return out, err
	}
	defer sc.release()
	for rows.Next() {
		out = reflect.Append(out, reflect.Zero(m.Type))
		if err := sc.scan(rows, out.Index(out.Len()-1)); err != nil {
			return out, err
		}
	}
	return out, rows.Err()
}

// scanAll reads every row into a new slice of the model's struct type and
// runs AfterFind hooks. The returned slice's elements are addressable.
func scanAll(ctx context.Context, rows *sql.Rows, m *meta.Model) (reflect.Value, error) {
	out, err := scanModels(rows, m)
	if err != nil {
		return out, err
	}
	if reflect.PointerTo(m.Type).Implements(afterFinderType) {
		for i := 0; i < out.Len(); i++ {
			if err := callHook(ctx, out.Index(i), hookAfterFind); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// scanInto scans raw query results into dst, which may be a pointer to a
// struct, a slice of structs (or struct pointers), a scalar, or a slice of
// scalars.
func scanInto(ctx context.Context, rows *sql.Rows, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		rows.Close()
		return fmt.Errorf("orm: scan destination must be a non-nil pointer, got %T", dst)
	}
	ev := rv.Elem()
	et := ev.Type()

	// A slice is one row per element, except bytes ([]byte, json.RawMessage
	// and other named byte slices), which are one value.
	if et.Kind() == reflect.Slice && et.Elem().Kind() != reflect.Uint8 {
		elem := et.Elem()
		base := elem
		if base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		if base.Kind() == reflect.Struct && !meta.IsColumnType(base) {
			m, err := meta.Of(base)
			if err != nil {
				rows.Close()
				return err
			}
			items, err := scanAll(ctx, rows, m)
			if err != nil {
				return err
			}
			return assignSlice(ev, items)
		}
		defer rows.Close()
		out := reflect.MakeSlice(et, 0, 8)
		for rows.Next() {
			p := reflect.New(elem)
			if err := scanScalar(rows, p.Interface()); err != nil {
				return err
			}
			out = reflect.Append(out, p.Elem())
		}
		if err := rows.Err(); err != nil {
			return err
		}
		ev.Set(out)
		return nil
	}

	if et.Kind() == reflect.Struct && !meta.IsColumnType(et) {
		m, err := meta.Of(et)
		if err != nil {
			rows.Close()
			return err
		}
		items, err := scanAll(ctx, rows, m)
		if err != nil {
			return err
		}
		if items.Len() == 0 {
			return ErrNotFound
		}
		ev.Set(items.Index(0))
		return nil
	}

	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return ErrNotFound
	}
	if err := scanScalar(rows, dst); err != nil {
		return err
	}
	return rows.Err()
}

// scanScalar scans the row's one column into p (a pointer). A NULL gives
// the zero value, as it does in a struct field: database/sql refuses NULL
// for a string, number or bool, so after a failed scan the column is read
// again through a **T, which takes NULL. Any other error is returned as
// is. Pointers and sql.Scanner types handle NULL themselves.
//
// Bytes ([]byte, json.RawMessage) are read as in a struct field: NULL is
// nil and an empty value an empty slice.
func scanScalar(rows *sql.Rows, p any) error {
	v := reflect.ValueOf(p).Elem()
	scanner := reflect.PointerTo(v.Type()).Implements(scannerType)
	if v.Kind() == reflect.Slice && !scanner {
		var h nullBytes
		if err := rows.Scan(&h); err != nil {
			return err
		}
		if !h.valid {
			v.SetZero()
		} else {
			v.Set(reflect.ValueOf(h.b).Convert(v.Type()))
		}
		return nil
	}
	err := rows.Scan(scalarDest(p))
	if err == nil {
		return nil
	}
	if k := v.Kind(); k == reflect.Pointer || k == reflect.Interface || scanner {
		return err
	}
	h := reflect.New(reflect.PointerTo(v.Type()))
	if rows.Scan(h.Interface()) != nil || !h.Elem().IsNil() {
		return err
	}
	v.SetZero()
	return nil
}

// assignSlice stores items ([]T) into dst ([]T or []*T).
func assignSlice(dst reflect.Value, items reflect.Value) error {
	if dst.Type().Elem().Kind() != reflect.Pointer {
		dst.Set(items)
		return nil
	}
	out := reflect.MakeSlice(dst.Type(), items.Len(), items.Len())
	for i := 0; i < items.Len(); i++ {
		out.Index(i).Set(items.Index(i).Addr())
	}
	dst.Set(out)
	return nil
}

// fastOK records the field offset for a fast destination; fields reached
// through an embedded pointer use the regular path.
func fastOK(m *meta.Model, f *meta.Field, c *colPlan) bool {
	off, ok := fieldOffset(m.Type, f.Index)
	c.off = off
	return ok
}

// nullUint reads an unsigned column into a uint field: the whole uint64
// range (MySQL's BIGINT UNSIGNED comes as uint64 or as text above the
// int64 range, which sql.NullInt64 refuses), NULL as 0, and a negative
// value kept apart (neg) so it is reported as an overflow.
type nullUint struct {
	u   uint64
	neg int64
}

func (n *nullUint) Scan(v any) error {
	*n = nullUint{}
	switch x := v.(type) {
	case nil:
	case int64:
		if x < 0 {
			n.neg = x
		} else {
			n.u = uint64(x)
		}
	case uint64:
		n.u = x
	case float64:
		if x != math.Trunc(x) || x < math.MinInt64 || x >= 1<<64 {
			return fmt.Errorf("orm: cannot read %v as an unsigned integer", x)
		}
		if x < 0 {
			n.neg = int64(x)
		} else {
			n.u = uint64(x)
		}
	case []byte:
		return n.parse(string(x))
	case string:
		return n.parse(x)
	default:
		return fmt.Errorf("orm: cannot read %T as an unsigned integer", v)
	}
	return nil
}

func (n *nullUint) parse(s string) error {
	if u, err := strconv.ParseUint(s, 10, 64); err == nil {
		n.u = u
		return nil
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil && i < 0 {
		n.neg = i
		return nil
	}
	return fmt.Errorf("orm: cannot read %q as an unsigned integer", s)
}

// nullBytes reads a column into a byte slice: NULL is nil, an empty value
// an empty (non-nil) slice, on every database. database/sql would copy an
// empty blob from SQLite (which the driver gives as a nil []byte) into a
// nil slice, the same as NULL. The bytes are always copied: the driver may
// reuse its buffer for the next row.
type nullBytes struct {
	b     []byte
	valid bool
}

func (n *nullBytes) Scan(v any) error {
	n.b, n.valid = nil, v != nil
	switch x := v.(type) {
	case nil:
	case []byte:
		n.b = append(make([]byte, 0, len(x)), x...)
	case string:
		n.b = append(make([]byte, 0, len(x)), x...)
	case int64:
		n.b = strconv.AppendInt(nil, x, 10)
	case float64:
		n.b = strconv.AppendFloat(nil, x, 'g', -1, 64)
	case bool:
		n.b = strconv.AppendBool(nil, x)
	case time.Time:
		n.b = x.AppendFormat(nil, time.RFC3339Nano)
	default:
		n.valid = false
		return fmt.Errorf("orm: cannot read %T as bytes", v)
	}
	return nil
}
