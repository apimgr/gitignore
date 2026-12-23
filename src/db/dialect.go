package db

import (
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	mssql "github.com/microsoft/go-mssqldb"
)

// Dialect describes the canonical engine family and driver-layer boundaries.
type Dialect struct {
	Name        string
	SQLDriver   string
	Locality    string
	TablePrefix string
	Implemented bool
}

// ResolveDialect maps configured aliases to a safe, public engine family.
func ResolveDialect(driver string) Dialect {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", "sqlite", "sqlite2", "sqlite3":
		return Dialect{Name: "sqlite", SQLDriver: "sqlite", Locality: "local", Implemented: true}
	case "libsql", "turso":
		return Dialect{Name: "libsql", SQLDriver: "libsql", Locality: "remote", TablePrefix: "srv_", Implemented: true}
	case "postgres", "postgresql", "pgsql":
		return Dialect{Name: "postgres", SQLDriver: "pgx", Locality: "remote", TablePrefix: "srv_"}
	case "mysql", "mariadb":
		return Dialect{Name: "mysql", SQLDriver: "mysql", Locality: "remote", TablePrefix: "srv_"}
	case "mssql":
		return Dialect{Name: "mssql", SQLDriver: "sqlserver", Locality: "remote", TablePrefix: "srv_"}
	default:
		return Dialect{Name: strings.ToLower(strings.TrimSpace(driver)), Locality: "remote"}
	}
}

func isColumnExistsError(err error, dialect string) bool {
	if err == nil {
		return false
	}
	switch normalizeDatabaseDriver(dialect) {
	case "sqlite", "libsql":
		message := strings.ToLower(err.Error())
		return strings.Contains(message, "duplicate column name")
	case "postgres":
		var databaseError *pgconn.PgError
		return errors.As(err, &databaseError) && databaseError.Code == "42701"
	case "mysql":
		var databaseError *mysql.MySQLError
		return errors.As(err, &databaseError) && databaseError.Number == 1060
	case "mssql":
		var databaseError mssql.Error
		if errors.As(err, &databaseError) {
			return databaseError.Number == 2705
		}
		var databaseErrorPointer *mssql.Error
		return errors.As(err, &databaseErrorPointer) && databaseErrorPointer != nil && databaseErrorPointer.Number == 2705
	default:
		return false
	}
}

func isRetryableWriteError(err error, dialect string) bool {
	if err == nil {
		return false
	}
	switch normalizeDatabaseDriver(dialect) {
	case "sqlite", "libsql":
		message := strings.ToLower(err.Error())
		return strings.Contains(message, "sqlite_busy") || strings.Contains(message, "sqlite_locked") || strings.Contains(message, "database is locked") || strings.Contains(message, "database table is locked")
	case "postgres":
		var databaseError *pgconn.PgError
		return errors.As(err, &databaseError) && (databaseError.Code == "40001" || databaseError.Code == "40P01")
	case "mysql":
		var databaseError *mysql.MySQLError
		return errors.As(err, &databaseError) && databaseError.Number == 1213
	case "mssql":
		var databaseError mssql.Error
		if errors.As(err, &databaseError) {
			return databaseError.Number == 1205
		}
		var databaseErrorPointer *mssql.Error
		return errors.As(err, &databaseErrorPointer) && databaseErrorPointer != nil && databaseErrorPointer.Number == 1205
	default:
		return false
	}
}

func addColumnStatement(dialect, table, column, definition string) string {
	dialect = normalizeDatabaseDriver(dialect)
	if dialect != "sqlite" {
		table = serverObjectName(table, true)
	}
	switch dialect {
	case "postgres":
		return "ALTER TABLE " + table + " ADD COLUMN IF NOT EXISTS " + column + " " + definition
	case "mssql":
		return "IF COL_LENGTH(N'dbo." + table + "', N'" + column + "') IS NULL ALTER TABLE dbo." + table + " ADD " + column + " " + definition
	default:
		return "ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition
	}
}
