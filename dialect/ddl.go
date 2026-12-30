package dialect

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mhdaslam790/kiln/schema"
)

// Raw compiles a raw statement, rewriting '?' placeholders.
func (d *sqlDialect) Raw(sql string, args []any) (Stmt, error) {
	b := &buf{d: d}
	if err := b.raw(sql, args, true); err != nil {
		return Stmt{}, err
	}
	return b.stmt(), nil
}

func (d *sqlDialect) DDL(op schema.Op) ([]Stmt, error) {
	one := func(s string) ([]Stmt, error) { return []Stmt{{SQL: s}}, nil }
	// Tables and columns here are always names, never expressions: quoted
	// whatever they hold ("display name", "it's"), per part ("s.t").
	t := d.ident
	switch o := op.(type) {
	case schema.CreateTable:
		return d.createTable(o)

	case schema.DropTable:
		s := "DROP TABLE "
		if o.IfExists {
			s += "IF EXISTS "
		}
		return one(s + t(o.Name))

	case schema.RenameTable:
		switch d.kind {
		case KindMySQL:
			return one("RENAME TABLE " + t(o.Name) + " TO " + t(o.NewName))
		case KindMSSQL:
			return one("EXEC sp_rename " + sqlString(t(o.Name)) + ", " + sqlString(bareName(o.NewName)))
		}
		// The new name can't carry a schema: the table stays in its own.
		return one("ALTER TABLE " + t(o.Name) + " RENAME TO " + d.quoteOne(bareName(o.NewName)))

	case schema.AddColumn:
		if o.Column.Unique && d.kind == KindSQLite {
			// SQLite cannot ADD COLUMN ... UNIQUE; add a unique index instead.
			c := o.Column
			c.Unique = false
			stmts, err := d.DDL(schema.AddColumn{Table: o.Table, Column: c})
			if err != nil {
				return nil, err
			}
			ix, err := d.createIndex(schema.CreateIndex{Table: o.Table, Name: schema.IndexName(o.Table, []string{c.Name}, true), Columns: []string{c.Name}, Unique: true})
			return append(stmts, ix...), err
		}
		def, err := d.columnDef(o.Column, true)
		if err != nil {
			return nil, err
		}
		ref := o.Column.Ref
		if ref != nil && d.kind == KindSQLite {
			// SQLite can only add a foreign key inline with the column.
			def += " REFERENCES " + t(ref.RefTable) + " (" + d.identList(ref.RefColumns) + ")"
			if ref.OnDelete != "" {
				def += " ON DELETE " + ref.OnDelete
			}
			if ref.OnUpdate != "" {
				def += " ON UPDATE " + ref.OnUpdate
			}
			ref = nil
		}
		add := "ALTER TABLE " + t(o.Table) + " ADD COLUMN " + def
		if d.kind == KindMSSQL {
			add = "ALTER TABLE " + t(o.Table) + " ADD " + def
		}
		stmts := []Stmt{{SQL: add}}
		if ref != nil {
			stmts = append(stmts, Stmt{SQL: "ALTER TABLE " + t(o.Table) + " ADD " + d.fkDef(*ref)})
		}
		return stmts, nil

	case schema.DropColumn:
		drop := Stmt{SQL: "ALTER TABLE " + t(o.Table) + " DROP COLUMN " + t(o.Name)}
		if d.kind == KindMSSQL {
			// SQL Server refuses to drop a column that still has a default
			// constraint (often auto-named, e.g. DF__users__age__3A81B327).
			return []Stmt{d.mssqlDropDefault(o.Table, o.Name), drop}, nil
		}
		return []Stmt{drop}, nil

	case schema.RenameColumn:
		if d.kind == KindMSSQL {
			return one("EXEC sp_rename " + sqlString(t(o.Table)+"."+d.quoteOne(o.Name)) + ", " + sqlString(o.NewName) + ", 'COLUMN'")
		}
		return one("ALTER TABLE " + t(o.Table) + " RENAME COLUMN " + t(o.Name) + " TO " + t(o.NewName))

	case schema.ChangeColumn:
		return d.changeColumn(o)

	case schema.AddForeignKey:
		if d.kind == KindSQLite {
			return nil, errors.New("dialect: SQLite cannot add a foreign key to an existing table; declare it in CreateTable")
		}
		return one("ALTER TABLE " + t(o.Table) + " ADD " + d.fkDef(o.Key))

	case schema.DropForeignKey:
		switch d.kind {
		case KindSQLite:
			return nil, errors.New("dialect: SQLite cannot drop a foreign key from an existing table")
		case KindMySQL:
			return one("ALTER TABLE " + t(o.Table) + " DROP FOREIGN KEY " + d.quoteOne(o.Name))
		}
		return one("ALTER TABLE " + t(o.Table) + " DROP CONSTRAINT " + d.quoteOne(o.Name))

	case schema.CreateIndex:
		return d.createIndex(o)

	case schema.DropIndex:
		switch d.kind {
		case KindMySQL:
			return one("DROP INDEX " + d.quoteOne(o.Name) + " ON " + t(o.Table))
		case KindMSSQL:
			s := "DROP INDEX "
			if o.IfExists {
				s += "IF EXISTS "
			}
			return one(s + d.quoteOne(o.Name) + " ON " + t(o.Table))
		}
		s := "DROP INDEX "
		if o.IfExists {
			s += "IF EXISTS "
		}
		// PostgreSQL and SQLite name an index by its schema, which is its
		// table's: "s"."idx" for a table "s.t".
		return one(s + d.indexName(o.Name, o.Table))

	case schema.AllowUnsafe:
		return nil, nil // lint marker, no SQL

	case schema.DeleteSoftDeleted:
		return one("DELETE FROM " + t(o.Table) + " WHERE " + t(o.Column) + " IS NOT NULL")

	case schema.Exec:
		st, err := d.Raw(o.SQL, o.Args)
		if err != nil {
			return nil, err
		}
		return []Stmt{st}, nil
	}
	return nil, fmt.Errorf("dialect: cannot compile %T", op)
}

func (d *sqlDialect) createTable(o schema.CreateTable) ([]Stmt, error) {
	var sb strings.Builder
	if o.IfNotExists && d.kind == KindMSSQL {
		sb.WriteString("IF OBJECT_ID(" + sqlString(d.ident(o.Name)) + ", 'U') IS NULL ")
	}
	sb.WriteString("CREATE TABLE ")
	if o.IfNotExists && d.kind != KindMSSQL {
		sb.WriteString("IF NOT EXISTS ")
	}
	sb.WriteString(d.ident(o.Name))
	sb.WriteString(" (")

	pk := o.PrimaryKey
	if len(pk) == 0 {
		for _, c := range o.Columns {
			if c.Primary {
				pk = append(pk, c.Name)
			}
		}
	}
	inlinePK := len(pk) == 1

	var parts []string
	for _, c := range o.Columns {
		c.Primary = inlinePK && c.Name == pk[0]
		def, err := d.columnDef(c, false)
		if err != nil {
			return nil, err
		}
		parts = append(parts, def)
	}
	if !inlinePK && len(pk) > 0 {
		parts = append(parts, "PRIMARY KEY ("+d.identList(pk)+")")
	}
	for _, u := range o.Uniques {
		parts = append(parts, "CONSTRAINT "+d.quoteOne(schema.IndexName(o.Name, u, true))+" UNIQUE ("+d.identList(u)+")")
	}
	for _, fk := range o.ForeignKeys {
		parts = append(parts, d.fkDef(fk))
	}
	sb.WriteString(strings.Join(parts, ", "))
	sb.WriteString(")")
	if o.Options != "" {
		sb.WriteString(" " + o.Options)
	}
	return []Stmt{{SQL: sb.String()}}, nil
}

// quoteList quotes index columns, which may be expressions: lower(email).
func (d *sqlDialect) quoteList(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = d.Quote(c)
	}
	return strings.Join(q, ", ")
}

// identList quotes columns that can only be names (keys, constraints).
func (d *sqlDialect) identList(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = d.ident(c)
	}
	return strings.Join(q, ", ")
}

// bareName is a table name without its schema: "s.t" is "t".
func bareName(table string) string {
	if i := strings.LastIndexByte(table, '.'); i >= 0 {
		return table[i+1:]
	}
	return table
}

// indexName quotes an index name for CREATE/DROP INDEX on PostgreSQL and
// SQLite, where an index lives in its table's schema and is named by it.
// A name that already has a schema is kept as given.
func (d *sqlDialect) indexName(name, table string) string {
	i := strings.LastIndexByte(table, '.')
	if i < 0 || strings.Contains(name, ".") || (d.kind != KindPostgres && d.kind != KindSQLite) {
		return d.ident(name)
	}
	return d.ident(table[:i]) + "." + d.quoteOne(name)
}

func (d *sqlDialect) fkDef(fk schema.ForeignKey) string {
	s := "CONSTRAINT " + d.quoteOne(fk.Name) + " FOREIGN KEY (" + d.identList(fk.Columns) + ") REFERENCES " +
		d.ident(fk.RefTable) + " (" + d.identList(fk.RefColumns) + ")"
	if fk.OnDelete != "" {
		s += " ON DELETE " + fk.OnDelete
	}
	if fk.OnUpdate != "" {
		s += " ON UPDATE " + fk.OnUpdate
	}
	return s
}

func (d *sqlDialect) createIndex(o schema.CreateIndex) ([]Stmt, error) {
	if o.Where != "" && d.kind == KindMySQL {
		return nil, errors.New("dialect: MySQL does not support partial indexes")
	}
	var sb strings.Builder
	if o.IfNotExists && d.kind == KindMSSQL {
		sb.WriteString("IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = " + sqlString(o.Name) +
			" AND object_id = OBJECT_ID(" + sqlString(d.ident(o.Table)) + ")) ")
	}
	sb.WriteString("CREATE ")
	if o.Unique {
		sb.WriteString("UNIQUE ")
	}
	sb.WriteString("INDEX ")
	if o.Concurrently && d.kind == KindPostgres {
		sb.WriteString("CONCURRENTLY ")
	}
	// MySQL has no CREATE INDEX IF NOT EXISTS; the flag is ignored there.
	if o.IfNotExists && (d.kind == KindPostgres || d.kind == KindSQLite) {
		sb.WriteString("IF NOT EXISTS ")
	}
	switch d.kind {
	case KindSQLite: // CREATE INDEX "s"."idx" ON "t": the schema goes on the index
		sb.WriteString(d.indexName(o.Name, o.Table) + " ON " + d.quoteOne(bareName(o.Table)))
	default: // PostgreSQL puts the index in its table's schema
		sb.WriteString(d.quoteOne(o.Name) + " ON " + d.ident(o.Table))
	}
	sb.WriteString(" (" + d.quoteList(o.Columns) + ")")
	if o.Where != "" {
		sb.WriteString(" WHERE " + o.Where)
	}
	return []Stmt{{SQL: sb.String()}}, nil
}

func (d *sqlDialect) changeColumn(o schema.ChangeColumn) ([]Stmt, error) {
	t, c := d.ident(o.Table), o.Column
	switch d.kind {
	case KindSQLite:
		return nil, errors.New("dialect: SQLite cannot change a column; recreate the table")
	case KindMySQL:
		def, err := d.columnDef(c, true)
		if err != nil {
			return nil, err
		}
		return []Stmt{{SQL: "ALTER TABLE " + t + " MODIFY COLUMN " + def}}, nil
	case KindMSSQL:
		typ, err := d.columnType(c)
		if err != nil {
			return nil, err
		}
		s := "ALTER TABLE " + t + " ALTER COLUMN " + d.ident(c.Name) + " " + typ
		if c.Required {
			s += " NOT NULL"
		} else {
			s += " NULL"
		}
		// A default constraint blocks ALTER COLUMN, and SQL Server keeps
		// defaults as separate constraints: drop it, alter, then re-add.
		stmts := []Stmt{d.mssqlDropDefault(o.Table, c.Name), {SQL: s}}
		if c.HasDef {
			lit, err := d.literal(c.Default)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, Stmt{SQL: "ALTER TABLE " + t + " ADD CONSTRAINT " +
				d.quoteOne("DF_"+strings.ReplaceAll(o.Table, ".", "_")+"_"+c.Name) + " DEFAULT " + d.nowDefault(c, lit) + " FOR " + d.ident(c.Name)})
		}
		return stmts, nil
	}
	typ, err := d.columnType(c)
	if err != nil {
		return nil, err
	}
	col := d.ident(c.Name)
	parts := []string{"ALTER COLUMN " + col + " TYPE " + typ}
	if c.Required {
		parts = append(parts, "ALTER COLUMN "+col+" SET NOT NULL")
	} else {
		parts = append(parts, "ALTER COLUMN "+col+" DROP NOT NULL")
	}
	if c.HasDef {
		lit, err := d.literal(c.Default)
		if err != nil {
			return nil, err
		}
		parts = append(parts, "ALTER COLUMN "+col+" SET DEFAULT "+lit)
	} else {
		// ChangeColumn describes the whole new column, as on MySQL and SQL
		// Server: no default given means no default.
		parts = append(parts, "ALTER COLUMN "+col+" DROP DEFAULT")
	}
	return []Stmt{{SQL: "ALTER TABLE " + t + " " + strings.Join(parts, ", ")}}, nil
}

// nowDefault writes a CURRENT_TIMESTAMP default of a DateTime column as
// the current time in UTC, the zone kiln writes and reads times in. MySQL
// and SQL Server store DATETIME / DATETIME2 without a zone and fill
// CURRENT_TIMESTAMP with the server's local time, which would read back
// hours off: they get UTC_TIMESTAMP (with the column's fractional digits;
// an expression default needs MySQL 8.0.13 or MariaDB 10.2) and
// SYSUTCDATETIME. PostgreSQL (TIMESTAMPTZ) and SQLite (UTC) keep it.
func (d *sqlDialect) nowDefault(c schema.Column, lit string) string {
	if c.Type != schema.DateTime || !strings.EqualFold(lit, "CURRENT_TIMESTAMP") {
		return lit
	}
	switch d.kind {
	case KindMySQL:
		p := c.Precision
		if p <= 0 {
			p = 6
		}
		return "(UTC_TIMESTAMP(" + strconv.Itoa(p) + "))"
	case KindMSSQL:
		return "SYSUTCDATETIME()"
	}
	return lit
}

func (d *sqlDialect) columnDef(c schema.Column, alter bool) (string, error) {
	typ, err := d.columnType(c)
	if err != nil {
		return "", err
	}
	s := d.ident(c.Name) + " " + typ
	if c.Unsigned && d.kind == KindMySQL {
		s += " UNSIGNED"
	}
	if c.Required || c.Primary {
		s += " NOT NULL"
	}
	if c.Type == schema.ID {
		switch d.kind {
		case KindMySQL:
			s += " AUTO_INCREMENT"
		case KindMSSQL:
			s += " IDENTITY(1,1)"
		}
	}
	if c.HasDef {
		lit, err := d.literal(c.Default)
		if err != nil {
			return "", err
		}
		s += " DEFAULT " + d.nowDefault(c, lit)
	}
	if c.Unique {
		s += " UNIQUE"
	}
	if c.Primary {
		s += " PRIMARY KEY"
		if c.Type == schema.ID && d.kind == KindSQLite {
			s += " AUTOINCREMENT"
		}
	} else if alter && c.Type == schema.ID {
		return "", errors.New("dialect: ID columns can only be added in CreateTable")
	}
	if c.Options != "" {
		s += " " + c.Options
	}
	return s, nil
}

func (d *sqlDialect) ColumnType(c schema.Column) (string, error) { return d.columnType(c) }

func (d *sqlDialect) columnType(c schema.Column) (string, error) {
	if c.SQLType != "" {
		return c.SQLType, nil
	}
	pg, my, lite := d.kind == KindPostgres, d.kind == KindMySQL, d.kind == KindSQLite
	pick := func(p, m, s, x string) string {
		switch {
		case pg:
			return p
		case my:
			return m
		case lite:
			return s
		}
		return x
	}
	prec := func(base string) string {
		if c.Precision > 0 {
			return base + "(" + strconv.Itoa(c.Precision) + ")"
		}
		if d.kind == KindMySQL {
			// MySQL keeps whole seconds by default (and rounds or cuts
			// the rest), so a time read back or compared with q.Eq would
			// not match the one written. Microseconds, as PostgreSQL.
			return base + "(6)"
		}
		return base
	}
	switch c.Type {
	case schema.ID:
		return pick("BIGSERIAL", "BIGINT", "INTEGER", "BIGINT"), nil
	case schema.Bool:
		return pick("BOOLEAN", "BOOL", "BOOLEAN", "BIT"), nil
	case schema.SmallInt:
		return "SMALLINT", nil
	case schema.Int:
		return pick("INTEGER", "INT", "INTEGER", "INT"), nil
	case schema.BigInt:
		return "BIGINT", nil
	case schema.Float:
		return pick("DOUBLE PRECISION", "DOUBLE", "REAL", "FLOAT"), nil
	case schema.Decimal:
		if c.Precision > 0 {
			return "DECIMAL(" + strconv.Itoa(c.Precision) + "," + strconv.Itoa(c.Scale) + ")", nil
		}
		return "DECIMAL", nil
	case schema.String:
		n := c.Limit
		if n <= 0 {
			n = 255
		}
		return pick("VARCHAR", "VARCHAR", "VARCHAR", "NVARCHAR") + "(" + strconv.Itoa(n) + ")", nil
	case schema.Text:
		return pick("TEXT", "TEXT", "TEXT", "NVARCHAR(MAX)"), nil
	case schema.Date:
		return "DATE", nil
	case schema.DateTime:
		return prec(pick("TIMESTAMPTZ", "DATETIME", "DATETIME", "DATETIME2")), nil
	case schema.Time:
		return prec("TIME"), nil
	case schema.Bytes:
		return pick("BYTEA", "LONGBLOB", "BLOB", "VARBINARY(MAX)"), nil
	case schema.JSON:
		return pick("JSONB", "JSON", "TEXT", "NVARCHAR(MAX)"), nil
	case schema.UUID:
		return pick("UUID", "CHAR(36)", "TEXT", "UNIQUEIDENTIFIER"), nil
	}
	return "", fmt.Errorf("dialect: unknown column type %q for %s", c.Type, c.Name)
}

func (d *sqlDialect) literal(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "NULL", nil
	case schema.Raw:
		return string(x), nil
	case string:
		if d.kind == KindMySQL {
			// MySQL reads a backslash in a string as an escape: C:\temp\
			// would end the string early, and a\nb would store a newline.
			x = strings.ReplaceAll(x, `\`, `\\`)
		}
		return sqlString(x), nil
	case bool:
		if d.kind == KindSQLite || d.kind == KindMSSQL {
			if x {
				return "1", nil
			}
			return "0", nil
		}
		if x {
			return "TRUE", nil
		}
		return "FALSE", nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", x), nil
	case float32, float64:
		return fmt.Sprintf("%v", x), nil
	case time.Time:
		return sqlString(x.UTC().Format("2006-01-02 15:04:05")), nil
	}
	return "", fmt.Errorf("dialect: unsupported default value %T", v)
}

// mssqlDropDefault drops the default constraint of table.column, whatever
// its name, if there is one.
func (d *sqlDialect) mssqlDropDefault(table, column string) Stmt {
	// EXEC('...' + f()) does not allow function calls, so the statement is
	// built in a variable and run with sp_executesql.
	return Stmt{SQL: "DECLARE @df sysname, @sql nvarchar(max); " +
		"SELECT @df = dc.name FROM sys.default_constraints dc " +
		"JOIN sys.columns c ON c.object_id = dc.parent_object_id AND c.column_id = dc.parent_column_id " +
		"WHERE dc.parent_object_id = OBJECT_ID(" + sqlString(d.ident(table)) + ") AND c.name = " + sqlString(column) + "; " +
		"IF @df IS NOT NULL BEGIN " +
		"SET @sql = N" + sqlString("ALTER TABLE "+d.ident(table)+" DROP CONSTRAINT ") + " + QUOTENAME(@df); " +
		"EXEC sp_executesql @sql; END"}
}

func sqlString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
