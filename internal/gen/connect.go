package gen

import (
	"errors"
	"fmt"
	"go/token"
	"os"
	"strings"
)

// connectFunc splits kiln.json's "connect" setting, "import/path.Func",
// into the package import path and the function name. ok is false when
// the setting is empty.
func (p *Project) connectFunc() (pkg, fn string, ok bool, err error) {
	c := strings.TrimSpace(p.Config.Connect)
	if c == "" {
		return "", "", false, nil
	}
	i := strings.LastIndex(c, ".")
	if i <= 0 || i < strings.LastIndex(c, "/") {
		return "", "", false, fmt.Errorf(`%s: "connect" must be "import/path.Func", e.g. %q (got %q)`,
			ConfigFile, p.Module+"/internal/database.Connect", c)
	}
	pkg, fn = c[:i], c[i+1:]
	if !token.IsIdentifier(fn) || !token.IsExported(fn) {
		return "", "", false, fmt.Errorf(`%s: "connect" function %q must be an exported Go identifier`, ConfigFile, fn)
	}
	if strings.HasPrefix(pkg, "./") || strings.HasPrefix(pkg, "/") {
		return "", "", false, fmt.Errorf(`%s: "connect" needs a full import path (%s/...), not %q`, ConfigFile, p.Module, pkg)
	}
	return pkg, fn, true, nil
}

// dbConn is how a program kiln generates opens the database: through the
// project's connect function when kiln.json names one, otherwise with
// orm.Connect on DATABASE_URL.
type dbConn struct {
	importLine string // inside import ( ... )
	call       string // expression of type (*orm.DB, error); needs ctx in scope
	hook       bool
}

func (p *Project) dbConn() (dbConn, error) {
	pkg, fn, ok, err := p.connectFunc()
	if err != nil {
		return dbConn{}, err
	}
	if ok {
		return dbConn{
			importLine: fmt.Sprintf("kilnconnect %q", pkg),
			call:       "kilnconnect." + fn + "(ctx)",
			hook:       true,
		}, nil
	}
	d := drivers[p.Config.Dialect]
	return dbConn{
		importLine: fmt.Sprintf("_ %q", d.Import),
		call:       fmt.Sprintf("orm.Connect(ctx, %q, os.Getenv(\"DATABASE_URL\"), dialect.%s())", d.Name, d.Dialect),
	}, nil
}

// checkDSN reports whether a command that needs the database can connect:
// with a connect function it rejects --dsn (the function decides which
// database to open); otherwise it needs --dsn or DATABASE_URL. need names
// the command for the error message.
func (p *Project) checkDSN(dsn, need string) error {
	c, err := p.dbConn()
	if err != nil {
		return err
	}
	if c.hook {
		if dsn != "" {
			return fmt.Errorf(`--dsn can't be used with "connect" in %s: %s opens the database`, ConfigFile, p.Config.Connect)
		}
		return nil
	}
	if dsn == "" && os.Getenv("DATABASE_URL") == "" {
		return errors.New(need + " needs DATABASE_URL (in .env or the environment) or --dsn")
	}
	return nil
}
