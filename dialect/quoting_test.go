package dialect

import (
	"strings"
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

func ddlOne(t *testing.T, k Kind, op schema.Op) string {
	t.Helper()
	st, err := all[k].DDL(op)
	if err != nil {
		t.Fatalf("%s %T: %v", k, op, err)
	}
	out := make([]string, len(st))
	for i, s := range st {
		out[i] = s.SQL
	}
	return strings.Join(out, ";\n")
}

// Tables, columns and constraint names in DDL are always quoted, whatever
// they hold; a schema-qualified table is quoted per part, and derived
// names leave the dot out.
func TestDDLQuotesNames(t *testing.T) {
	ct := schema.CreateTable{Name: "s.t", Columns: []schema.Column{
		{Name: "id", Type: schema.BigInt, Primary: true},
		{Name: "it's", Type: schema.String},
		{Name: "a b", Type: schema.BigInt},
	}, Uniques: [][]string{{"it's", "a b"}}, ForeignKeys: []schema.ForeignKey{
		{Name: schema.ForeignKeyName("s.t", "a b"), Columns: []string{"a b"}, RefTable: "s.u", RefColumns: []string{"id"}},
	}}
	cases := []struct {
		op   schema.Op
		want map[Kind]string
	}{
		{ct, map[Kind]string{
			KindPostgres: `CREATE TABLE "s"."t" ("id" BIGINT NOT NULL PRIMARY KEY, "it's" VARCHAR(255), "a b" BIGINT, CONSTRAINT "uniq_s_t_it's_a b" UNIQUE ("it's", "a b"), CONSTRAINT "fk_s_t_a b" FOREIGN KEY ("a b") REFERENCES "s"."u" ("id"))`,
			KindMSSQL:    `CREATE TABLE [s].[t] ([id] BIGINT NOT NULL PRIMARY KEY, [it's] NVARCHAR(255), [a b] BIGINT, CONSTRAINT [uniq_s_t_it's_a b] UNIQUE ([it's], [a b]), CONSTRAINT [fk_s_t_a b] FOREIGN KEY ([a b]) REFERENCES [s].[u] ([id]))`,
		}},
		{schema.CreateTable{Name: "s.t", IfNotExists: true, Columns: []schema.Column{{Name: "id", Type: schema.BigInt}}}, map[Kind]string{
			KindMSSQL: `IF OBJECT_ID('[s].[t]', 'U') IS NULL CREATE TABLE [s].[t] ([id] BIGINT)`,
		}},
		{schema.DropColumn{Table: "s.t", Name: "a b"}, map[Kind]string{
			KindPostgres: `ALTER TABLE "s"."t" DROP COLUMN "a b"`,
			KindMySQL:    "ALTER TABLE `s`.`t` DROP COLUMN `a b`",
		}},
		{schema.RenameColumn{Table: "s.t", Name: "it's", NewName: "a]b"}, map[Kind]string{
			KindPostgres: `ALTER TABLE "s"."t" RENAME COLUMN "it's" TO "a]b"`,
			KindMSSQL:    `EXEC sp_rename '[s].[t].[it''s]', 'a]b', 'COLUMN'`,
		}},
		{schema.RenameTable{Name: "s.t", NewName: "s.t2"}, map[Kind]string{
			KindPostgres: `ALTER TABLE "s"."t" RENAME TO "t2"`,
			KindSQLite:   "ALTER TABLE `s`.`t` RENAME TO `t2`",
			KindMySQL:    "RENAME TABLE `s`.`t` TO `s`.`t2`",
			KindMSSQL:    `EXEC sp_rename '[s].[t]', 't2'`,
		}},
		{schema.CreateIndex{Table: "s.t", Name: "idx_s_t_a", Columns: []string{"a", "lower(b)"}}, map[Kind]string{
			KindPostgres: `CREATE INDEX "idx_s_t_a" ON "s"."t" ("a", lower(b))`,
			KindSQLite:   "CREATE INDEX `s`.`idx_s_t_a` ON `t` (`a`, lower(b))",
			KindMySQL:    "CREATE INDEX `idx_s_t_a` ON `s`.`t` (`a`, lower(b))",
			KindMSSQL:    `CREATE INDEX [idx_s_t_a] ON [s].[t] ([a], lower(b))`,
		}},
		{schema.CreateIndex{Table: "s.t", Name: "ix", Columns: []string{"a"}, IfNotExists: true}, map[Kind]string{
			KindMSSQL: `IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = 'ix' AND object_id = OBJECT_ID('[s].[t]')) CREATE INDEX [ix] ON [s].[t] ([a])`,
		}},
		{schema.DropIndex{Table: "s.t", Name: "ix"}, map[Kind]string{
			KindPostgres: `DROP INDEX "s"."ix"`,
			KindSQLite:   "DROP INDEX `s`.`ix`",
			KindMySQL:    "DROP INDEX `ix` ON `s`.`t`",
			KindMSSQL:    `DROP INDEX [ix] ON [s].[t]`,
		}},
		{schema.DropIndex{Table: "s.t", Name: "other.ix"}, map[Kind]string{
			KindPostgres: `DROP INDEX "other"."ix"`,
		}},
		{schema.DropIndex{Table: "t", Name: "ix"}, map[Kind]string{
			KindPostgres: `DROP INDEX "ix"`,
		}},
		{schema.DropForeignKey{Table: "s.t", Name: "fk_s_t_a b"}, map[Kind]string{
			KindPostgres: `ALTER TABLE "s"."t" DROP CONSTRAINT "fk_s_t_a b"`,
			KindMySQL:    "ALTER TABLE `s`.`t` DROP FOREIGN KEY `fk_s_t_a b`",
		}},
		{schema.ChangeColumn{Table: "s.t", Column: schema.Column{Name: "a b", Type: schema.Int, HasDef: true, Default: 1}}, map[Kind]string{
			KindMSSQL: `DECLARE @df sysname, @sql nvarchar(max); SELECT @df = dc.name FROM sys.default_constraints dc JOIN sys.columns c ON c.object_id = dc.parent_object_id AND c.column_id = dc.parent_column_id WHERE dc.parent_object_id = OBJECT_ID('[s].[t]') AND c.name = 'a b'; IF @df IS NOT NULL BEGIN SET @sql = N'ALTER TABLE [s].[t] DROP CONSTRAINT ' + QUOTENAME(@df); EXEC sp_executesql @sql; END;
ALTER TABLE [s].[t] ALTER COLUMN [a b] INT NULL;
ALTER TABLE [s].[t] ADD CONSTRAINT [DF_s_t_a b] DEFAULT 1 FOR [a b]`,
		}},
		{schema.DeleteSoftDeleted{Table: "s.t", Column: "deleted at"}, map[Kind]string{
			KindPostgres: `DELETE FROM "s"."t" WHERE "deleted at" IS NOT NULL`,
		}},
		{schema.AddColumn{Table: "s.t", Column: schema.Column{Name: "u id", Type: schema.BigInt,
			Ref: &schema.ForeignKey{Name: "fk_s_t_u id", Columns: []string{"u id"}, RefTable: "s.u", RefColumns: []string{"id"}}}}, map[Kind]string{
			KindSQLite:   "ALTER TABLE `s`.`t` ADD COLUMN `u id` BIGINT REFERENCES `s`.`u` (`id`)",
			KindPostgres: `ALTER TABLE "s"."t" ADD COLUMN "u id" BIGINT;` + "\n" + `ALTER TABLE "s"."t" ADD CONSTRAINT "fk_s_t_u id" FOREIGN KEY ("u id") REFERENCES "s"."u" ("id")`,
		}},
	}
	for _, c := range cases {
		for k, want := range c.want {
			if got := ddlOne(t, k, c.op); got != want {
				t.Errorf("%s %T\n got: %s\nwant: %s", k, c.op, got, want)
			}
		}
	}
}
