package db

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	mssql "github.com/microsoft/go-mssqldb"
)

func TestResolveDialectCanonicalizesFamilies(t *testing.T) {
	cases := []struct {
		input, name, sqlDriver, locality, prefix string
		implemented                              bool
	}{
		{"sqlite3", "sqlite", "sqlite", "local", "", true},
		{"turso", "libsql", "libsql", "remote", "srv_", true},
		{"postgresql", "postgres", "pgx", "remote", "srv_", false},
		{"mariadb", "mysql", "mysql", "remote", "srv_", false},
		{"mssql", "mssql", "sqlserver", "remote", "srv_", false},
	}
	for _, test := range cases {
		t.Run(test.input, func(t *testing.T) {
			got := ResolveDialect(test.input)
			if got.Name != test.name || got.SQLDriver != test.sqlDriver || got.Locality != test.locality || got.TablePrefix != test.prefix || got.Implemented != test.implemented {
				t.Fatalf("ResolveDialect(%q) = %+v", test.input, got)
			}
		})
	}
}

func TestIsColumnExistsErrorUsesDriverCodes(t *testing.T) {
	tests := []struct {
		name    string
		dialect string
		err     error
		want    bool
	}{
		{"sqlite duplicate column", "sqlite", errors.New("SQL logic error: duplicate column name: scope"), true},
		{"postgres duplicate column", "postgres", &pgconn.PgError{Code: "42701"}, true},
		{"mysql duplicate column", "mysql", &mysql.MySQLError{Number: 1060}, true},
		{"mssql duplicate column", "mssql", mssql.Error{Number: 2705}, true},
		{"postgres other error", "postgres", &pgconn.PgError{Code: "42P01"}, false},
		{"mysql other error", "mysql", &mysql.MySQLError{Number: 1062}, false},
		{"mssql other error", "mssql", mssql.Error{Number: 2627}, false},
		{"unknown dialect", "unknown", errors.New("duplicate column name"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isColumnExistsError(test.err, test.dialect); got != test.want {
				t.Fatalf("isColumnExistsError(%v, %q) = %t, want %t", test.err, test.dialect, got, test.want)
			}
		})
	}
}

func TestIsRetryableWriteErrorUsesDriverCodes(t *testing.T) {
	tests := []struct {
		name    string
		dialect string
		err     error
		want    bool
	}{
		{"sqlite locked", "sqlite", errors.New("database is locked"), true},
		{"postgres serialization", "postgres", &pgconn.PgError{Code: "40001"}, true},
		{"postgres deadlock", "postgres", &pgconn.PgError{Code: "40P01"}, true},
		{"mysql deadlock", "mysql", &mysql.MySQLError{Number: 1213}, true},
		{"mssql deadlock", "mssql", mssql.Error{Number: 1205}, true},
		{"mysql duplicate", "mysql", &mysql.MySQLError{Number: 1062}, false},
		{"mssql constraint", "mssql", mssql.Error{Number: 2627}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isRetryableWriteError(test.err, test.dialect); got != test.want {
				t.Fatalf("isRetryableWriteError(%v, %q) = %t, want %t", test.err, test.dialect, got, test.want)
			}
		})
	}
}

func TestAddColumnStatementUsesDialectGuard(t *testing.T) {
	tests := []struct {
		dialect string
		want    string
	}{
		{"sqlite", "ALTER TABLE security_reports ADD COLUMN status TEXT NOT NULL DEFAULT ''"},
		{"postgres", "ALTER TABLE srv_security_reports ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT ''"},
		{"mysql", "ALTER TABLE srv_security_reports ADD COLUMN status TEXT NOT NULL DEFAULT ''"},
		{"mssql", "IF COL_LENGTH(N'dbo.srv_security_reports', N'status') IS NULL ALTER TABLE dbo.srv_security_reports ADD status TEXT NOT NULL DEFAULT ''"},
	}
	for _, test := range tests {
		t.Run(test.dialect, func(t *testing.T) {
			if got := addColumnStatement(test.dialect, "security_reports", "status", "TEXT NOT NULL DEFAULT ''"); got != test.want {
				t.Fatalf("addColumnStatement(%q) = %q, want %q", test.dialect, got, test.want)
			}
		})
	}
}
