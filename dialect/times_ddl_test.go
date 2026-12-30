package dialect

import (
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

// DateTime columns: microseconds on MySQL unless a precision is given,
// and a CURRENT_TIMESTAMP default written as the current time in UTC
// where the column keeps no zone (MySQL, SQL Server).
func TestDateTimeColumns(t *testing.T) {
	now := schema.Column{Name: "at", Type: schema.DateTime, Required: true, Default: schema.Raw("CURRENT_TIMESTAMP"), HasDef: true}
	p3 := now
	p3.Precision = 3
	tm := schema.Column{Name: "t", Type: schema.Time}
	lower := schema.Column{Name: "d", Type: schema.DateTime, Default: schema.Raw("current_timestamp"), HasDef: true}
	other := schema.Column{Name: "e", Type: schema.String, Default: schema.Raw("CURRENT_TIMESTAMP"), HasDef: true}
	for _, c := range []struct {
		name string
		op   schema.Op
		want want
	}{
		{"now", schema.AddColumn{Table: "x", Column: now}, want{
			KindPostgres: `ALTER TABLE "x" ADD COLUMN "at" TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP`,
			KindMySQL:    "ALTER TABLE `x` ADD COLUMN `at` DATETIME(6) NOT NULL DEFAULT (UTC_TIMESTAMP(6))",
			KindSQLite:   "ALTER TABLE `x` ADD COLUMN `at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP",
			KindMSSQL:    "ALTER TABLE [x] ADD [at] DATETIME2 NOT NULL DEFAULT SYSUTCDATETIME()",
		}},
		{"precision 3", schema.AddColumn{Table: "x", Column: p3}, want{
			KindMySQL: "ALTER TABLE `x` ADD COLUMN `at` DATETIME(3) NOT NULL DEFAULT (UTC_TIMESTAMP(3))",
			KindMSSQL: "ALTER TABLE [x] ADD [at] DATETIME2(3) NOT NULL DEFAULT SYSUTCDATETIME()",
		}},
		{"time", schema.AddColumn{Table: "x", Column: tm}, want{
			KindPostgres: `ALTER TABLE "x" ADD COLUMN "t" TIME`,
			KindMySQL:    "ALTER TABLE `x` ADD COLUMN `t` TIME(6)",
		}},
		{"lower case", schema.AddColumn{Table: "x", Column: lower}, want{
			KindMySQL: "ALTER TABLE `x` ADD COLUMN `d` DATETIME(6) DEFAULT (UTC_TIMESTAMP(6))",
		}},
		{"not a time", schema.AddColumn{Table: "x", Column: other}, want{
			KindMySQL: "ALTER TABLE `x` ADD COLUMN `e` VARCHAR(255) DEFAULT CURRENT_TIMESTAMP",
		}},
		{"change", schema.ChangeColumn{Table: "x", Column: now}, want{
			KindMySQL: "ALTER TABLE `x` MODIFY COLUMN `at` DATETIME(6) NOT NULL DEFAULT (UTC_TIMESTAMP(6))",
		}},
	} {
		got := map[Kind]string{}
		for k := range c.want {
			got[k] = ddlOne(t, k, c.op)
		}
		check(t, c.name, got, c.want)
	}
	// SQL Server re-adds the default as its own constraint.
	if got := ddlOne(t, KindMSSQL, schema.ChangeColumn{Table: "x", Column: now}); !strings.HasSuffix(got, "ALTER TABLE [x] ALTER COLUMN [at] DATETIME2 NOT NULL;\nALTER TABLE [x] ADD CONSTRAINT [DF_x_at] DEFAULT SYSUTCDATETIME() FOR [at]") {
		t.Errorf("mssql change:\n%s", got)
	}
}
