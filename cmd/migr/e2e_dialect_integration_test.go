//go:build integration

package main

import (
	"os"
	"testing"
)

// mysqlDSNEnv overrides the MySQL server the dialect case runs against, as it does for the driver's own suite.
const mysqlDSNEnv = "MIGR_TEST_MYSQL80_DSN"

// mysqlDefaultDSN matches test/docker-compose.yml's mysql80 service.
const mysqlDefaultDSN = "migr:migr@tcp(127.0.0.1:25480)/migr"

func TestPostgreSQLSQLSplitsOnlyWhereItsOwnQuotingEnds(t *testing.T) {
	checkDialect(t, dialectCase{
		driver: "postgres",
		dsn:    dsn(),
		up: "CREATE TABLE e2e_dialect (id int PRIMARY KEY, note text, bits int);\n" +
			"INSERT INTO e2e_dialect VALUES (1, E'it\\'s; fine', 5 # 3);\n" +
			"INSERT INTO e2e_dialect VALUES (2, 'C:\\', 1);",
		down:       "DROP TABLE e2e_dialect;",
		statements: 3,
	})
}

func TestMySQLSQLSplitsOnlyWhereItsOwnQuotingEnds(t *testing.T) {
	server := mysqlDefaultDSN
	if override := os.Getenv(mysqlDSNEnv); override != "" {
		server = override
	}

	checkDialect(t, dialectCase{
		driver: "mysql",
		dsn:    server,
		up: "# a comment with a quote: don't; split\n" +
			"CREATE TABLE `e2e_dialect;t` (id int PRIMARY KEY, note varchar(64));\n" +
			"INSERT INTO `e2e_dialect;t` VALUES (1, 'C:\\'), (2, 'it''s; fine');",
		down:       "DROP TABLE `e2e_dialect;t`;",
		statements: 2,
	})
}
