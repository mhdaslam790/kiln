package orm

import (
	"context"
	"reflect"
	"strings"

	"github.com/mhdaslam790/kiln/dialect"
	"github.com/mhdaslam790/kiln/internal/meta"
)

// A rolled-back transaction leaves the database as it was, but kiln also
// writes into your structs: the new primary key, created_at / updated_at /
// deleted_at, the lock version. Left in place they no longer match the
// database: the struct claims an id no row has, and a retried transaction
// (WithRetry) updates with a version the row never reached and fails with
// ErrStale. So inside a transaction kiln records those fields before each
// write and puts them back when the transaction, or the savepoint the
// write ran in, rolls back.

type undoField struct {
	dst reflect.Value // the struct field kiln is about to change
	old reflect.Value // its value before
}

// remember records the fields kiln manages on v before a write, when ctx
// carries a transaction (outside one there is nothing to roll back).
func (db *DB) remember(ctx context.Context, m *meta.Model, v reflect.Value) {
	st := db.txFrom(ctx)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, f := range [...]*meta.Field{m.PK, m.CreatedAt, m.UpdatedAt, m.DeletedAt, m.Version} {
		if f == nil {
			continue
		}
		dst := v.FieldByIndex(f.Index)
		old := reflect.New(dst.Type()).Elem()
		old.Set(dst)
		st.undo = append(st.undo, undoField{dst, old})
	}
}

// undoMark returns the position a savepoint rolls back to.
func (st *txState) undoMark() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.undo)
}

// forget drops the record once the transaction committed.
func (st *txState) forget() {
	st.mu.Lock()
	defer st.mu.Unlock()
	clear(st.undo) // drop the references to your structs
	st.undo = nil
}

// commitRolledBack reports a commit error saying for certain that the
// transaction rolled back: a serialization failure or deadlock, a deferred
// constraint, or pgx's report of a transaction an earlier error aborted.
// Other errors (a lost connection) leave it unknown whether it committed,
// so the values kiln set are kept.
func (db *DB) commitRolledBack(err error) bool {
	return strings.Contains(err.Error(), "commit unexpectedly resulted in rollback") ||
		db.dialect.Classify(err) != dialect.ErrOther
}

// revert restores, newest first, every field recorded after mark.
func (st *txState) revert(mark int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := len(st.undo) - 1; i >= mark; i-- {
		st.undo[i].dst.Set(st.undo[i].old)
	}
	clear(st.undo[mark:]) // drop the references to your structs
	st.undo = st.undo[:mark]
}
