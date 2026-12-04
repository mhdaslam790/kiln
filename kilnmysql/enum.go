// Package kilnmysql adds MySQL and MariaDB extras to kiln. For now, that is
// the ENUM column type:
//
//	s.CreateTable("people", func(t *schema.Table) {
//		t.ID("id")
//		t.String("mood", schema.Required(), kilnmysql.Enum("happy", "sad"))
//	})
//
// Nothing here runs unless you use it.
package kilnmysql

import (
	"strings"

	"github.com/mhdaslam790/kiln/schema"
)

// Enum is the column option for an ENUM('a','b',...) column. Unlike a
// PostgreSQL enum, a MySQL ENUM is not a named type: the values belong to
// the column. To add or remove a value, change the column with the full new
// list:
//
//	s.AlterTable("people", func(a *schema.AlterTable) {
//		a.ChangeColumn("mood", schema.String, schema.Required(),
//			kilnmysql.Enum("happy", "sad", "calm"))
//	})
//
// In Go the column is a string type (type Mood string). Values are kept in
// the order given, which is the order MySQL sorts them by.
//
// Enum panics if no values are given, or if a value holds a backslash: what
// a backslash means in a string literal depends on the server's SQL mode
// (NO_BACKSLASH_ESCAPES), so it can't be written safely.
func Enum(values ...string) schema.ColumnOption {
	return schema.SQLType(enumType(values))
}

func enumType(values []string) string {
	if len(values) == 0 {
		panic("kilnmysql: Enum needs at least one value")
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		if strings.Contains(v, `\`) {
			panic("kilnmysql: Enum value " + v + " holds a backslash")
		}
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	// No spaces after the commas, as MySQL writes COLUMN_TYPE, so that
	// kiln diff sees the inspected column as the same type.
	return "ENUM(" + strings.Join(quoted, ",") + ")"
}
