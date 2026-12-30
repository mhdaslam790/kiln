package dialect

import (
	"testing"

	"github.com/mhdaslam790/kiln/q"
	"github.com/mhdaslam790/kiln/schema"
)

// q.F is always a quoted name, per part.
func TestColumnRefIsQuoted(t *testing.T) {
	got, _ := selectAll(t, q.From("t").Where(q.Eq("a", q.F("t.b) OR (1=1"))))
	check(t, "F", got, want{
		KindPostgres: `SELECT * FROM "t" WHERE "a" = "t"."b) OR (1=1"`,
		KindMySQL:    "SELECT * FROM `t` WHERE `a` = `t`.`b) OR (1=1`",
		KindMSSQL:    `SELECT * FROM [t] WHERE [a] = [t].[b) OR (1=1]`,
	})
	st, err := all[KindPostgres].Update("t", []q.Mutation{q.Set("a", q.F(`b"c`))}, q.Eq("id", 1))
	if err != nil || st.SQL != `UPDATE "t" SET "a" = "b""c" WHERE "id" = $1` {
		t.Errorf("Set F: %q %v", st.SQL, err)
	}
}

// String defaults keep backslashes on MySQL, where a backslash escapes.
func TestStringLiteralBackslashes(t *testing.T) {
	col := schema.Column{Name: "p", Type: schema.String, HasDef: true, Default: `C:\t'x\`}
	for k, w := range map[Kind]string{
		KindMySQL:    "ALTER TABLE `t` ADD COLUMN `p` VARCHAR(255) DEFAULT 'C:\\\\t''x\\\\'",
		KindPostgres: `ALTER TABLE "t" ADD COLUMN "p" VARCHAR(255) DEFAULT 'C:\t''x\'`,
		KindSQLite:   "ALTER TABLE `t` ADD COLUMN `p` VARCHAR(255) DEFAULT 'C:\\t''x\\'",
		KindMSSQL:    `ALTER TABLE [t] ADD [p] NVARCHAR(255) DEFAULT 'C:\t''x\'`,
	} {
		st, err := all[k].DDL(schema.AddColumn{Table: "t", Column: col})
		if err != nil || len(st) != 1 || st[0].SQL != w {
			t.Errorf("%s: %v %v\nwant: %s", k, st, err, w)
		}
	}
}
