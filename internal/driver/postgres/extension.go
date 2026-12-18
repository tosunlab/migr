package postgres

import (
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// compileCreateExtension installs an extension and then refuses the migration if it landed outside the tracked schema.
func compileCreateExtension(op ir.CreateExtension) ([]driver.Statement, error) {
	if problem := checkIdentifier("extension", op.Extension); problem != "" {
		return nil, refuse(op, problem)
	}

	create := "CREATE EXTENSION " + quote(op.Extension)
	if op.Version != nil {
		create += " VERSION " + quoteLiteral(*op.Version)
	}

	return []driver.Statement{
		{SQL: create + terminator},
		{SQL: placementGuard(op.Extension) + terminator},
	}, nil
}

// compileDropExtension removes an extension, failing rather than cascading to whatever still depends on it.
func compileDropExtension(op ir.DropExtension) ([]driver.Statement, error) {
	if problem := checkIdentifier("extension", op.Extension); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP EXTENSION " + quote(op.Extension) + " RESTRICT"), nil
}

// placementGuard raises inside the create's own transaction when the extension did not land in the current schema, comparing schema names rather than casting one to regnamespace.
func placementGuard(name string) string {
	literal := quoteLiteral(name)

	return "DO $migr$ BEGIN " +
		"IF (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace " +
		"WHERE e.extname = " + literal + ") IS DISTINCT FROM current_schema() THEN " +
		"RAISE EXCEPTION 'extension % was installed into schema %, not the current schema %: its " +
		"control file pins it to another schema, where migr does not track it; install it with raw SQL " +
		"if you need it there', " + literal + ", " +
		"(SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace " +
		"WHERE e.extname = " + literal + "), current_schema(); " +
		"END IF; END $migr$"
}
