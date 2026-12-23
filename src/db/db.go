package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"log"
	mrand "math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	_ "modernc.org/sqlite"
)

var (
	conn               *sql.DB
	readConn           *sql.DB
	remoteReadConn     *sql.DB
	sqliteConn         bool
	activeDialect      string
	appSecretsExisted  bool
	databaseHadData    bool
	localSQLitePath    string
	localCache         *remoteSQLiteCache
	mu                 sync.RWMutex
	securityReportMu   sync.Mutex
	criticalErrorMu    sync.RWMutex
	criticalErrorFn    func(error)
	ownerTokenIDColumn = "id"
)

const (
	// readTimeout bounds simple SELECT queries (AI.md PART 10 Query Timeouts).
	readTimeout = 5 * time.Second
	// writeTimeout bounds INSERT/UPDATE/DELETE queries (AI.md PART 10).
	writeTimeout = 10 * time.Second
)

type queryExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Transaction interface {
	Exec(query string, args ...any) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type dialectExecutor struct {
	queryExecutor
	dialect string
}

func (executor dialectExecutor) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return executor.queryExecutor.ExecContext(ctx, rewriteDialectQuery(query, executor.dialect), args...)
}

func (executor dialectExecutor) Exec(query string, args ...any) (sql.Result, error) {
	return executor.ExecContext(context.Background(), query, args...)
}

func (executor dialectExecutor) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return executor.queryExecutor.QueryContext(ctx, rewriteDialectQuery(query, executor.dialect), args...)
}

func (executor dialectExecutor) Query(query string, args ...any) (*sql.Rows, error) {
	return executor.QueryContext(context.Background(), query, args...)
}

func (executor dialectExecutor) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return executor.queryExecutor.QueryRowContext(ctx, rewriteDialectQuery(query, executor.dialect), args...)
}

func (executor dialectExecutor) QueryRow(query string, args ...any) *sql.Row {
	return executor.QueryRowContext(context.Background(), query, args...)
}

// ConnectionConfig selects SQLite or a remote libSQL database.
type ConnectionConfig struct {
	Driver        string
	URL           string
	Token         string
	LegacySecrets map[string]string
	Pool          PoolConfig
	Cache         CacheConfig
}

// CacheConfig enables an optional local SQLite mirror for a remote libSQL store.
type CacheConfig struct {
	Enabled      bool
	Path         string
	SyncInterval time.Duration
	OfflineMode  bool
	MaxAge       time.Duration
}

// PoolConfig configures reusable database connections.
type PoolConfig struct {
	MaxOpen     int
	MaxIdle     int
	MaxLifetime time.Duration
	MaxIdleTime time.Duration
}

// readCtx returns a context with the standard read-query deadline.
func readCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), readTimeout)
}

// writeCtx returns a context with the standard write-query deadline.
func writeCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), writeTimeout)
}

// Init opens (or creates) the SQLite database and runs schema migrations
func Init(dataDir string, configured ...ConnectionConfig) error {
	mu.Lock()
	defer mu.Unlock()
	localSQLitePath = ""
	appSecretsExisted = false
	connection := ConnectionConfig{Driver: "sqlite"}
	if len(configured) > 0 {
		connection = configured[0]
		if strings.TrimSpace(connection.Driver) == "" {
			connection.Driver = "sqlite"
		}
	}
	pool := connection.Pool
	if pool.MaxOpen < 1 {
		pool.MaxOpen = 25
	}
	if pool.MaxIdle < 1 || pool.MaxIdle > pool.MaxOpen {
		pool.MaxIdle = min(5, pool.MaxOpen)
	}
	if pool.MaxLifetime <= 0 {
		pool.MaxLifetime = 5 * time.Minute
	}
	if pool.MaxIdleTime <= 0 {
		pool.MaxIdleTime = time.Minute
	}
	driverName := normalizeDatabaseDriver(connection.Driver)
	if driverName != "sqlite" && driverName != "libsql" && driverName != "postgres" && driverName != "mysql" && driverName != "mssql" {
		return fmt.Errorf("unsupported server.database.driver %q", connection.Driver)
	}
	if driverName == "sqlite" && connection.Cache.Enabled {
		return errors.New("server.database.cache is supported only with server.database.driver=libsql")
	}
	activeDialect = driverName
	databaseHadData = false

	// DATABASE_DIR is an init-only override (AI.md PART 5 "Init-Only Variables",
	// PART 26): when set it takes precedence over the default {data_dir}/db
	// location. Read once at startup.
	dsn := connection.URL
	switch driverName {
	case "sqlite":
		dbDir := filepath.Join(dataDir, "db")
		if v := strings.TrimSpace(os.Getenv("DATABASE_DIR")); v != "" {
			dbDir = v
		}
		if err := os.MkdirAll(dbDir, 0750); err != nil {
			return fmt.Errorf("failed to create db directory: %w", err)
		}
		if dsn == "" {
			dsn = filepath.Join(dbDir, "server.db")
		}
	case "libsql":
		if connection.Cache.Enabled {
			connection.Cache.Path = ResolveLocalCachePath(dataDir, connection.Cache.Path)
		}
		var err error
		dsn, err = libSQLURL(dsn, connection.Token)
		if err != nil {
			return err
		}
	case "mysql":
		var err error
		dsn, err = mysqlDSN(dsn)
		if err != nil {
			return err
		}
	}
	writeDSN, readDSN := dsn, dsn
	sqlitePath := ""
	if driverName == "sqlite" {
		sqlitePath = sqliteDatabasePath(dsn)
		writeDSN = sqliteDSN(dsn, "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate")
		readDSN = sqliteDSN(dsn, "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=query_only(1)")
	}
	c, err := sql.Open(registerMetricsDriverFor(driverName), writeDSN)
	if err != nil {
		return errors.New("failed to open configured database")
	}
	r, err := sql.Open(registerMetricsDriverFor(driverName), readDSN)
	if err != nil {
		_ = c.Close()
		return errors.New("failed to open configured database reader")
	}

	// Bound the connection pool. SQLite serializes writers, so a single open
	// connection avoids "database is locked" contention while WAL still allows
	// concurrent readers (AI.md PART 10).
	writeMaxOpen := pool.MaxOpen
	writeMaxIdle := pool.MaxIdle
	if driverName == "sqlite" {
		writeMaxOpen = 1
		writeMaxIdle = 1
	}
	c.SetMaxOpenConns(writeMaxOpen)
	c.SetMaxIdleConns(writeMaxIdle)
	c.SetConnMaxLifetime(writerMaxLifetime(driverName, pool.MaxLifetime))
	c.SetConnMaxIdleTime(pool.MaxIdleTime)
	r.SetMaxOpenConns(pool.MaxOpen)
	r.SetMaxIdleConns(pool.MaxIdle)
	r.SetConnMaxLifetime(pool.MaxLifetime)
	r.SetConnMaxIdleTime(pool.MaxIdleTime)

	// Verify the connection is actually reachable before proceeding.
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	remoteOnline := true
	if err := c.PingContext(pingCtx); err != nil {
		if driverName != "libsql" || !connection.Cache.Enabled || !connection.Cache.OfflineMode {
			pingCancel()
			_ = c.Close()
			_ = r.Close()
			return errors.New("failed to connect to configured database")
		}
		remoteOnline = false
	}
	tokenIDColumn := "id"
	if remoteOnline {
		if err := r.PingContext(pingCtx); err != nil {
			if driverName != "libsql" || !connection.Cache.Enabled || !connection.Cache.OfflineMode {
				pingCancel()
				_ = c.Close()
				_ = r.Close()
				return errors.New("failed to connect to configured database reader")
			}
			remoteOnline = false
		}
	}
	if err := pingCtx.Err(); err != nil && remoteOnline {
		pingCancel()
		_ = c.Close()
		_ = r.Close()
		return errors.New("failed to connect to configured database")
	}
	pingCancel()

	// Schema initialization and migrations use the AI.md PART 10 migration
	// timeout, separately from the short connection ping.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if driverName == "sqlite" {
		var journalMode string
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journalMode); err != nil {
			_ = c.Close()
			_ = r.Close()
			return fmt.Errorf("failed to set WAL mode: %w", err)
		}
		if !strings.EqualFold(journalMode, "wal") {
			_ = c.Close()
			_ = r.Close()
			return fmt.Errorf("SQLite database at %s does not support WAL mode (reported %q)", dsn, journalMode)
		}
		if _, err := c.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
			_ = c.Close()
			_ = r.Close()
			return fmt.Errorf("failed to enable foreign keys: %w", err)
		}
	}

	if remoteOnline {
		if driverName != "sqlite" {
			hasData, err := remoteDatabaseHasData(ctx, c, driverName)
			if err != nil {
				_ = c.Close()
				_ = r.Close()
				return fmt.Errorf("failed to inspect configured database state: %w", err)
			}
			databaseHadData = hasData
		}
		secretsExisted := false
		// Reconcile schema drift and create the schema in one write transaction.
		if err := writeWithDB(ctx, c, driverName, "database schema", func(tx Transaction) error {
			dialectTx := dialectExecutor{queryExecutor: tx, dialect: driverName}
			// Phase 1 creates missing tables only; existing table key types remain untouched.
			if err := createSchema(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to create schema tables: %w", err)
			}
			// Phase 2 adds every column needed by data migrations and indexes.
			if err := addSchemaColumns(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to add schema columns: %w", err)
			}
			// Phase 3 rewrites legacy data only after all destination columns exist.
			if err := migrateSchemaData(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to migrate schema data: %w", err)
			}
			column, err := migrateOwnerTokenPublicIDs(ctx, dialectTx)
			if err != nil {
				return fmt.Errorf("failed to migrate owner token public IDs: %w", err)
			}
			tokenIDColumn = column
			if err := migrateCanonicalState(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to migrate canonical server state: %w", err)
			}
			var secretCount int
			if err := dialectTx.QueryRowContext(ctx, "SELECT COUNT(*) FROM app_secrets").Scan(&secretCount); err != nil {
				return fmt.Errorf("failed to inspect application secrets: %w", err)
			}
			secretsExisted = secretCount > 0
			if err := importLegacySecrets(ctx, dialectTx, connection.LegacySecrets); err != nil {
				return fmt.Errorf("failed to import legacy application secrets: %w", err)
			}
			if err := initializeGeneratedAppSecrets(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to initialize generated application secrets: %w", err)
			}
			if _, err := dialectTx.ExecContext(ctx, `UPDATE api_tokens SET scope = 'global' WHERE kind = 'primary'`); err != nil {
				return fmt.Errorf("failed to migrate primary owner token scopes: %w", err)
			}
			// Phase 4 creates indexes after every referenced column is present.
			if err := createSchemaIndexes(ctx, dialectTx); err != nil {
				return fmt.Errorf("failed to create schema indexes: %w", err)
			}
			return nil
		}); err != nil {
			_ = c.Close()
			_ = r.Close()
			return err
		}
		ownerTokenIDColumn = tokenIDColumn
		appSecretsExisted = secretsExisted
	}

	conn = c
	remoteReadConn = r
	readConn = r
	sqliteConn = driverName == "sqlite"
	localSQLitePath = sqlitePath
	localCache = nil
	if driverName == "libsql" && connection.Cache.Enabled {
		cacheRemote, err := sql.Open("libsql", dsn)
		if err != nil {
			conn, readConn, remoteReadConn = nil, nil, nil
			_ = c.Close()
			_ = r.Close()
			return errors.New("failed to open local cache remote connection")
		}
		cache, _, err := openRemoteSQLiteCache(ctx, cacheRemote, dsn, connection.Cache)
		if err != nil {
			conn, readConn, remoteReadConn = nil, nil, nil
			_ = c.Close()
			_ = r.Close()
			_ = cacheRemote.Close()
			return fmt.Errorf("initialize local database cache: %w", err)
		}
		localCache = cache
		readConn = cache.reader
	}
	if !remoteOnline {
		column, err := detectOwnerTokenIDColumn(ctx, readConn)
		if err != nil {
			conn, readConn, remoteReadConn = nil, nil, nil
			_ = c.Close()
			_ = r.Close()
			return fmt.Errorf("failed to detect cached owner token IDs: %w", err)
		}
		ownerTokenIDColumn = column
	}
	if !remoteOnline && localCache != nil {
		secretsExisted := false
		if err := writeWithDB(ctx, localCache.writer, "sqlite", "initialize cached application secrets", func(tx Transaction) error {
			var secretCount int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM app_secrets").Scan(&secretCount); err != nil {
				return err
			}
			secretsExisted = secretCount > 0
			if err := importLegacySecrets(ctx, tx, connection.LegacySecrets); err != nil {
				return err
			}
			return initializeGeneratedAppSecrets(ctx, tx)
		}); err != nil {
			conn, readConn, remoteReadConn = nil, nil, nil
			_ = c.Close()
			_ = r.Close()
			return fmt.Errorf("failed to initialize generated application secrets: %w", err)
		}
		appSecretsExisted = secretsExisted
	}
	if err := loadRateLimitEvents(ctx, readConn); err != nil {
		conn, readConn = nil, nil
		sqliteConn = false
		activeDialect = ""
		databaseHadData = false
		_ = c.Close()
		_ = r.Close()
		return fmt.Errorf("failed to load rate-limit counters: %w", err)
	}
	if err := loadHotTokenUses(ctx, readConn); err != nil {
		conn, readConn = nil, nil
		sqliteConn = false
		activeDialect = ""
		_ = c.Close()
		_ = r.Close()
		return fmt.Errorf("failed to load owner-token counters: %w", err)
	}
	startHotCounterFlusher()
	return nil
}

func importLegacySecrets(ctx context.Context, tx queryExecutor, secrets map[string]string) error {
	allowed := map[string]bool{
		"installation_secret": true, "installation_secret_previous": true,
		"installation_secret_previous_until": true, "encryption_key_previous": true,
		"encryption_key_previous_until": true,
	}
	for name, value := range secrets {
		if !allowed[name] || strings.TrimSpace(value) == "" {
			return errors.New("invalid legacy application secret")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_secrets(name, value, updated_at)
			VALUES(?, ?, ?) ON CONFLICT(name) DO NOTHING`, name, value, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

// ApplicationSecret returns one of the generated 32-byte application secrets.
func ApplicationSecret(name string) ([]byte, error) {
	if name != "installation_secret" && name != "cookie_signing_key" && name != "csrf_token_secret" {
		return nil, errors.New("unknown application secret")
	}
	mu.RLock()
	reader := readConn
	mu.RUnlock()
	if reader == nil {
		return nil, errors.New("database is not initialized")
	}
	ctx, cancel := readCtx()
	defer cancel()
	var encoded string
	if err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", name).Scan(&encoded); err != nil {
		return nil, err
	}
	secret, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("stored application secret is invalid")
	}
	return secret, nil
}

func ApplicationSecretsExistedAtInit() bool {
	mu.RLock()
	defer mu.RUnlock()
	return appSecretsExisted
}

func DatabaseHadDataAtInit() bool {
	mu.RLock()
	defer mu.RUnlock()
	return databaseHadData
}

func SeedSQLiteDatabase(ctx context.Context, sourcePath string) error {
	mu.RLock()
	initialized := conn != nil
	dialect := activeDialect
	hasData := databaseHadData
	mu.RUnlock()
	if !initialized {
		return errors.New("database is not initialized")
	}
	if dialect == "sqlite" {
		return errors.New("SQLite database seeding requires a remote database destination")
	}
	if hasData {
		return errors.New("refusing to seed a remote database that contained data before restore")
	}
	source, err := sql.Open("sqlite", sourcePath)
	if err != nil {
		return errors.New("failed to open verified SQLite restore database")
	}
	defer func() { _ = source.Close() }()
	if err := source.PingContext(ctx); err != nil {
		return errors.New("failed to read verified SQLite restore database")
	}
	tables := []string{
		"rate_limits", "rate_limit_events", "audit_log", "scheduler_tasks", "scheduler_history", "backups",
		"ip_blocks", "server_stats", "server_stat_hours", "pgp_key_metadata", "security_reports",
		"security_thanks", "owners", "api_tokens",
	}
	return WriteBulk(ctx, func(tx Transaction) error {
		for _, table := range tables {
			rows, err := source.QueryContext(ctx, "SELECT * FROM "+table)
			if err != nil {
				return fmt.Errorf("read SQLite restore table %s: %w", table, err)
			}
			columns, err := rows.Columns()
			if err != nil {
				_ = rows.Close()
				return err
			}
			remoteTable := serverObjectName(table, true)
			identity := dialect == "mssql" && sqliteIdentityTable(table)
			if identity {
				if _, err := tx.ExecContext(ctx, "SET IDENTITY_INSERT dbo."+remoteTable+" ON"); err != nil {
					_ = rows.Close()
					return err
				}
			}
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",")
			statement := "INSERT INTO " + table + " (" + strings.Join(columns, ", ") + ") VALUES (" + placeholders + ")"
			for rows.Next() {
				values := make([]any, len(columns))
				destinations := make([]any, len(columns))
				for index := range values {
					destinations[index] = &values[index]
				}
				if err := rows.Scan(destinations...); err != nil {
					_ = rows.Close()
					return fmt.Errorf("scan SQLite restore table %s: %w", table, err)
				}
				if dialect == "postgres" {
					convertSQLiteBooleanValues(table, columns, values)
				}
				if _, err := tx.ExecContext(ctx, statement, values...); err != nil {
					_ = rows.Close()
					return fmt.Errorf("seed %s row: %w", table, err)
				}
			}
			rowErr := rows.Err()
			if closeErr := rows.Close(); closeErr != nil && rowErr == nil {
				rowErr = closeErr
			}
			if rowErr != nil {
				return fmt.Errorf("read SQLite restore table %s: %w", table, rowErr)
			}
			if identity {
				if _, err := tx.ExecContext(ctx, "SET IDENTITY_INSERT dbo."+remoteTable+" OFF"); err != nil {
					return err
				}
			}
			if dialect == "postgres" && hasIDColumn(ctx, source, table) {
				query := "SELECT setval(pg_get_serial_sequence('" + remoteTable + "', 'id'), COALESCE(MAX(id), 1), COUNT(*) > 0) FROM " + table
				if _, err := tx.ExecContext(ctx, query); err != nil {
					return fmt.Errorf("advance PostgreSQL sequence for %s: %w", table, err)
				}
			}
		}
		return nil
	})
}

func hasIDColumn(ctx context.Context, source *sql.DB, table string) bool {
	rows, err := source.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid, notNull, primary int
		var name, declared string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &declared, &notNull, &defaultValue, &primary); err != nil {
			return false
		}
		if name == "id" {
			return true
		}
	}
	return false
}

func sqliteIdentityTable(table string) bool {
	switch table {
	case "rate_limit_events", "audit_log", "scheduler_history", "backups":
		return true
	default:
		return false
	}
}

func convertSQLiteBooleanValues(table string, columns []string, values []any) {
	for index, column := range columns {
		if (table == "pgp_key_metadata" && column == "revoked") || (table == "security_reports" && column == "cve_requested") {
			if number, ok := values[index].(int64); ok {
				values[index] = number != 0
			}
		}
	}
}

func initializeGeneratedAppSecrets(ctx context.Context, tx queryExecutor) error {
	now := time.Now().UTC().Format(time.RFC3339)
	for _, name := range []string{"installation_secret", "cookie_signing_key", "csrf_token_secret"} {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_secrets(name, value, updated_at)
			VALUES(?, ?, ?) ON CONFLICT(name) DO NOTHING`, name, base64.StdEncoding.EncodeToString(secret), now); err != nil {
			return err
		}
	}
	return nil
}

func writerMaxLifetime(driver string, configured time.Duration) time.Duration {
	if driver == "sqlite" {
		return 0
	}
	return configured
}

func sqliteDSN(raw, options string) string {
	dsn := raw
	if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return dsn + separator + options
}

// migrateCanonicalState copies legacy state into the canonical schema without
// deleting any source rows or tables. Each operation is safe to repeat.
func migrateCanonicalState(ctx context.Context, c queryExecutor) error {
	legacyScheduler, err := columnExists(ctx, c, "server_scheduler_state", "task_id")
	if err != nil {
		return err
	}
	if legacyScheduler {
		_, err = c.ExecContext(ctx, `INSERT INTO scheduler_tasks
			(id, name, enabled, schedule, last_run, next_run, last_status, last_error, run_count, fail_count)
			SELECT task_id, task_name, enabled, schedule,
				CASE WHEN last_run IS NULL OR last_run = '' THEN NULL ELSE CAST(strftime('%s', last_run) AS INTEGER) END,
				CASE WHEN next_run IS NULL OR next_run = '' THEN NULL ELSE CAST(strftime('%s', next_run) AS INTEGER) END,
				last_status, last_error, run_count, fail_count
			FROM server_scheduler_state WHERE task_id <> ''
			ON CONFLICT(id) DO NOTHING`)
		if err != nil {
			return err
		}
	} else {
		legacyTask, err := columnExists(ctx, c, "server_scheduler_state", "task")
		if err != nil {
			return err
		}
		if legacyTask {
			_, err = c.ExecContext(ctx, `INSERT INTO scheduler_tasks
				(id, name, enabled, schedule, last_run, next_run, last_status, last_error)
				SELECT task, task, 1, '',
					CASE WHEN last_run IS NULL OR last_run = '' THEN NULL ELSE CAST(strftime('%s', last_run) AS INTEGER) END,
					CASE WHEN next_run IS NULL OR next_run = '' THEN NULL ELSE CAST(strftime('%s', next_run) AS INTEGER) END,
					COALESCE(status, ''), ''
				FROM server_scheduler_state WHERE task <> ''
				ON CONFLICT(id) DO NOTHING`)
			if err != nil {
				return err
			}
		}
	}
	legacySecretKey, err := columnExists(ctx, c, "app_secrets", "key")
	if err != nil {
		return err
	}
	canonicalSecretName, err := columnExists(ctx, c, "app_secrets", "name")
	if err != nil {
		return err
	}
	if legacySecretKey && canonicalSecretName {
		_, err = c.ExecContext(ctx, "UPDATE app_secrets SET name = key WHERE name IS NULL OR name = ''")
		if err != nil {
			return err
		}
	}
	return nil
}

func normalizeDatabaseDriver(driver string) string {
	return ResolveDialect(driver).Name
}

func libSQLURL(rawURL, token string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "libsql" && parsed.Scheme != "https") {
		return "", errors.New("server.database.url is invalid for libSQL; use libsql:// or https:// URL form")
	}
	query := parsed.Query()
	if token != "" && query.Get("authToken") == "" {
		query.Set("authToken", token)
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

func mysqlDSN(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "mysql" || parsed.Hostname() == "" {
		return "", errors.New("server.database.url is invalid for MySQL or MariaDB; use mysql://user:password@host/database")
	}
	cfg := mysqlDriver.NewConfig()
	cfg.User = parsed.User.Username()
	cfg.Passwd, _ = parsed.User.Password()
	cfg.Net = "tcp"
	cfg.Addr = parsed.Host
	cfg.DBName = strings.TrimPrefix(parsed.Path, "/")
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	for key, values := range parsed.Query() {
		if len(values) == 0 {
			continue
		}
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		cfg.Params[key] = values[len(values)-1]
	}
	return cfg.FormatDSN(), nil
}

// Close closes the database connection
func Close() error {
	stopHotCounterFlusher()
	if client := rateLimitRedis.Swap(nil); client != nil {
		if err := client.Close(); err != nil {
			return err
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if conn != nil {
		current := conn
		conn = nil
		reader := readConn
		readConn = nil
		remoteReader := remoteReadConn
		remoteReadConn = nil
		cache := localCache
		localCache = nil
		isSQLite := sqliteConn
		sqliteConn = false
		activeDialect = ""
		localSQLitePath = ""
		if cache != nil {
			if err := cache.close(); err != nil {
				_ = current.Close()
				if remoteReader != nil {
					_ = remoteReader.Close()
				}
				return err
			}
		}
		if remoteReader != nil && remoteReader != reader && remoteReader != current {
			if err := remoteReader.Close(); err != nil {
				_ = current.Close()
				return err
			}
		}
		if cache == nil && reader != nil && reader != current {
			if isSQLite {
				if _, err := current.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
					_ = current.Close()
					_ = reader.Close()
					return err
				}
			}
			if err := reader.Close(); err != nil {
				_ = current.Close()
				return err
			}
		}
		return current.Close()
	}
	return nil
}

// ProbeWrite verifies that the active database accepts a transactional write
// without leaving persistent state behind.
func ProbeWrite() error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return ProbeWriteContext(ctx)
}

// ProbeWriteContext verifies a transactional write within the caller's deadline
// without leaving persistent state behind.
func ProbeWriteContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("database write probe requires a context")
	}
	mu.RLock()
	writer := conn
	mu.RUnlock()
	if writer == nil {
		return sql.ErrConnDone
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("generate database write probe: %w", err)
	}
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_secrets(name, value, updated_at) VALUES(?, ?, ?)`, "_maintenance_probe_"+hex.EncodeToString(nonce[:]), "probe", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}

// Probe checks trivial read and rollback-only write operations on their
// respective handles. Each operation receives its own deadline from the caller.
func Probe(ctx context.Context) error {
	if ctx == nil {
		return errors.New("database probe requires a context")
	}
	readCtx, cancelRead := context.WithTimeout(ctx, 5*time.Second)
	err := PingContext(readCtx)
	cancelRead()
	if err != nil {
		return fmt.Errorf("database read probe: %w", err)
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWrite()
	if err := ProbeWriteContext(writeCtx); err != nil {
		return fmt.Errorf("database write probe: %w", err)
	}
	return nil
}

// SnapshotSQLite creates a consistent point-in-time copy through SQLite's
// online backup mechanism. The caller owns and removes destinationPath.
func SnapshotSQLite(ctx context.Context, destinationPath string) error {
	mu.RLock()
	writer, isSQLite := conn, sqliteConn
	mu.RUnlock()
	if writer == nil {
		return sql.ErrConnDone
	}
	if !isSQLite {
		return errors.New("online SQLite snapshot requested for a remote database")
	}
	if _, err := os.Stat(destinationPath); err == nil {
		return fmt.Errorf("snapshot destination already exists: %s", destinationPath)
	} else if !os.IsNotExist(err) {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if _, err := writer.ExecContext(ctx, "VACUUM INTO ?", destinationPath); err != nil {
		return fmt.Errorf("create SQLite online backup: %w", err)
	}
	return nil
}

// LocalDatabasePath resolves the configured SQLite database file location.
func LocalDatabasePath(dataDir string) string {
	mu.RLock()
	path, initialized := localSQLitePath, conn != nil && sqliteConn
	mu.RUnlock()
	if initialized && path != "" {
		return path
	}
	dbDir := filepath.Join(dataDir, "db")
	if override := strings.TrimSpace(os.Getenv("DATABASE_DIR")); override != "" {
		dbDir = override
	}
	return filepath.Join(dbDir, "server.db")
}

func sqliteDatabasePath(dsn string) string {
	if dsn == "" || dsn == ":memory:" {
		return ""
	}
	path := dsn
	if strings.HasPrefix(dsn, "file:") {
		parsed, err := url.Parse(dsn)
		if err == nil {
			path = parsed.Path
			if parsed.Opaque != "" {
				path = parsed.Opaque
			}
			if parsed.Host != "" {
				path = "//" + parsed.Host + path
			}
		}
	}
	if path == "" || path == ":memory:" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path, _ = filepath.Abs(path)
	}
	return filepath.Clean(path)
}

// ResolveLocalCachePath places relative cache paths under the application data directory.
func ResolveLocalCachePath(dataDir, configuredPath string) string {
	path := strings.TrimSpace(os.ExpandEnv(configuredPath))
	if path == "" {
		path = filepath.Join(dataDir, "db", "cache.db")
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(dataDir, path)
	}
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	return filepath.Clean(path)
}

// IsSQLite reports whether the initialized store uses a local SQLite file.
func IsSQLite() bool {
	mu.RLock()
	defer mu.RUnlock()
	return conn != nil && sqliteConn
}

// LocalCachePath returns the configured local libSQL cache file location.
func LocalCachePath(dataDir string) string {
	mu.RLock()
	cache := localCache
	mu.RUnlock()
	if cache != nil {
		return cache.path
	}
	return filepath.Join(dataDir, "db", "cache.db")
}

// Read runs fn against the query-only handle with the standard read deadline.
// Callers never receive the writer through the read path.
func Read(ctx context.Context, fn func(context.Context, *sql.DB) error) error {
	mu.RLock()
	reader := readConn
	mu.RUnlock()
	if reader == nil {
		return sql.ErrConnDone
	}
	bounded, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return fn(bounded, reader)
}

// Write executes one short transaction and retries SQLite busy/locked failures
// with bounded exponential backoff and jitter.
func Write(ctx context.Context, fn func(Transaction) error) error {
	caller := "unknown"
	if pc, _, _, ok := runtime.Caller(1); ok {
		if fn := runtime.FuncForPC(pc); fn != nil {
			caller = fn.Name()
		}
	}
	mu.RLock()
	writer := conn
	dialect := activeDialect
	mu.RUnlock()
	if writer == nil {
		return sql.ErrConnDone
	}
	return writeWithDB(ctx, writer, dialect, caller, fn)
}

func WriteBulk(ctx context.Context, fn func(Transaction) error) error {
	mu.RLock()
	writer := conn
	dialect := activeDialect
	mu.RUnlock()
	if writer == nil {
		return sql.ErrConnDone
	}
	bounded, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tx, err := writer.BeginTx(bounded, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(dialectExecutor{queryExecutor: tx, dialect: dialect}); err != nil {
		return err
	}
	return tx.Commit()
}

func writeWithDB(ctx context.Context, writer *sql.DB, dialect, caller string, fn func(Transaction) error) error {
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	var err error
	hadBusy := false
	for attempt := 0; attempt < 5; attempt++ {
		tx, beginErr := writer.BeginTx(ctx, nil)
		if beginErr != nil {
			err = beginErr
		} else if callbackErr := fn(dialectExecutor{queryExecutor: tx, dialect: dialect}); callbackErr != nil {
			_ = tx.Rollback()
			err = callbackErr
		} else {
			err = tx.Commit()
		}
		busy := isRetryableWriteError(err, dialect)
		hadBusy = hadBusy || busy
		if !busy || attempt == 4 {
			waited := time.Since(started)
			recordWriteWait(waited, hadBusy)
			if waited > time.Second {
				log.Printf("WARN db.busy wait_ms=%d caller=%s", waited.Milliseconds(), caller)
			}
			if isCriticalWriteError(err) {
				criticalErrorMu.RLock()
				handler := criticalErrorFn
				criticalErrorMu.RUnlock()
				if handler != nil {
					handler(err)
				}
			}
			return err
		}
		wait := 25*time.Millisecond*time.Duration(1<<attempt) + time.Duration(mrand.Int64N(int64(25*time.Millisecond)))
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
	return err
}

// SetCriticalErrorHandler registers the callback used when a database write
// fails because the database is unavailable or its storage cannot be written.
func SetCriticalErrorHandler(handler func(error)) {
	criticalErrorMu.Lock()
	criticalErrorFn = handler
	criticalErrorMu.Unlock()
}

func isCriticalWriteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sql.ErrConnDone) || errors.Is(err, driver.ErrBadConn) {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"disk is full", "database or disk is full", "readonly database", "read-only database", "disk i/o error", "unable to open database file", "connection refused", "connection reset", "connection timed out", "no such host", "server misbehaving", "database is closed"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// ConnectionStats reports the current database pool state for operational
// metrics without exposing the connection itself to other packages.
func ConnectionStats() (open, inUse int) {
	mu.RLock()
	current := conn
	mu.RUnlock()
	if current == nil {
		return 0, 0
	}
	stats := current.Stats()
	mu.RLock()
	reader := readConn
	mu.RUnlock()
	if reader != nil {
		readStats := reader.Stats()
		return stats.OpenConnections + readStats.OpenConnections, stats.InUse + readStats.InUse
	}
	return stats.OpenConnections, stats.InUse
}

// ConnectionPoolStats returns a snapshot of connection-pool health for
// authenticated diagnostics without exposing the database handle.
func ConnectionPoolStats() sql.DBStats {
	mu.RLock()
	current := conn
	mu.RUnlock()
	if current == nil {
		return sql.DBStats{}
	}
	return current.Stats()
}

// migrateSchema adds canonical columns and performs only the specification-defined
// security_reports column rename; existing table and primary-key shapes stay intact.
func migrateSchema(ctx context.Context, c queryExecutor) error {
	// Legacy scheduler state is copied into scheduler_tasks after the canonical
	// table is created. Keep the source table intact: schema updates are additive.
	securityTable, err := columnExists(ctx, c, "security_reports", "tracking_id")
	if err != nil {
		return err
	}
	if securityTable {
		hasBody, err := columnExists(ctx, c, "security_reports", "body_enc")
		if err != nil {
			return err
		}
		if !hasBody {
			hasLegacyBody, err := columnExists(ctx, c, "security_reports", "encrypted_body")
			if err != nil {
				return err
			}
			if hasLegacyBody {
				if _, err := c.ExecContext(ctx, "ALTER TABLE security_reports RENAME COLUMN encrypted_body TO body_enc"); err != nil {
					return err
				}
			}
		}
		for _, column := range []struct{ name, definition string }{
			{"security_id", "TEXT NOT NULL DEFAULT ''"}, {"body_alg", "TEXT NOT NULL DEFAULT 'aes-256-gcm'"}, {"contact_enc", "BLOB"},
			{"credit_pref", "TEXT NOT NULL DEFAULT 'no'"}, {"credit_name", "TEXT"}, {"cve_requested", "BOOLEAN NOT NULL DEFAULT FALSE"},
			{"researcher_comment", "TEXT NOT NULL DEFAULT ''"}, {"disclosure_date", "TEXT NOT NULL DEFAULT ''"},
			{"updated_at", "DATETIME NOT NULL DEFAULT ''"}, {"token_last_used", "DATE"}, {"closed_at", "DATETIME"},
		} {
			exists, err := columnExists(ctx, c, "security_reports", column.name)
			if err != nil {
				return err
			}
			if !exists {
				statement := addColumnStatement(activeDialect, "security_reports", column.name, column.definition)
				if _, err := c.ExecContext(ctx, statement); err != nil {
					if isColumnExistsError(err, activeDialect) {
						continue
					}
					return err
				}
			}
		}
	}
	return nil
}

func migrateSchemaData(ctx context.Context, c queryExecutor) error {
	securityTable, err := columnExists(ctx, c, "security_reports", "tracking_id")
	if err != nil || !securityTable {
		return err
	}
	hasLegacyComment, err := columnExists(ctx, c, "security_reports", "status_comment")
	if err != nil {
		return err
	}
	if hasLegacyComment {
		if _, err := c.ExecContext(ctx, "UPDATE security_reports SET researcher_comment = status_comment WHERE researcher_comment = '' AND status_comment <> ''"); err != nil {
			return err
		}
	}
	hasLegacyStatusDay, err := columnExists(ctx, c, "security_reports", "last_status_access_day")
	if err != nil {
		return err
	}
	if hasLegacyStatusDay {
		if _, err := c.ExecContext(ctx, "UPDATE security_reports SET token_last_used = last_status_access_day WHERE token_last_used IS NULL AND last_status_access_day <> ''"); err != nil {
			return err
		}
	}
	query := `UPDATE security_reports SET updated_at = COALESCE(NULLIF(updated_at, ''), created_at, CURRENT_TIMESTAMP)
		WHERE updated_at IS NULL OR updated_at = ''`
	if activeDialect == "postgres" || activeDialect == "mysql" || activeDialect == "mssql" {
		query = `UPDATE security_reports SET updated_at = COALESCE(updated_at, created_at, CURRENT_TIMESTAMP)
			WHERE updated_at IS NULL`
	}
	_, err = c.ExecContext(ctx, rewriteDialectQuery(query, activeDialect))
	return err
}

func addSchemaColumns(ctx context.Context, c queryExecutor) error {
	if err := migrateSchema(ctx, c); err != nil {
		return err
	}
	for _, column := range []struct{ table, name, definition string }{
		{"app_secrets", "name", "TEXT"},
		{"api_tokens", "token_last4", "TEXT NOT NULL DEFAULT ''"},
		{"api_tokens", "scope", "TEXT NOT NULL DEFAULT 'read-write' CHECK (scope IN ('read', 'read-write', 'global'))"},
	} {
		if err := ensureColumn(ctx, c, column.table, column.name, column.definition); err != nil {
			return err
		}
	}
	if activeDialect == "mysql" {
		if err := ensureColumn(ctx, c, "api_tokens", "active_primary_owner", "VARCHAR(191) GENERATED ALWAYS AS (CASE WHEN kind = 'primary' AND revoked_at IS NULL THEN owner_id ELSE NULL END) STORED"); err != nil {
			return err
		}
	}
	idType, err := columnExists(ctx, c, "api_tokens", "public_id")
	if err != nil {
		return err
	}
	if !idType {
		declaredType, exists, err := columnType(ctx, c, "api_tokens", "id")
		if err != nil {
			return err
		}
		integerID := exists && (strings.EqualFold(strings.TrimSpace(declaredType), "INTEGER") || strings.EqualFold(strings.TrimSpace(declaredType), "INT"))
		if integerID {
			if err := ensureColumn(ctx, c, "api_tokens", "public_id", "TEXT"); err != nil {
				return err
			}
		}
	}
	return nil
}

// columnExists reports whether the named column is present on the table. A
// missing table yields false with no error.
func columnExists(ctx context.Context, c queryExecutor, table, column string) (bool, error) {
	if activeDialect == "" || activeDialect == "sqlite" || activeDialect == "libsql" {
		rows, err := c.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
		if err != nil {
			return false, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var ordinal, notNull, primaryKey int
			var name, columnType string
			var defaultValue sql.NullString
			if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
				return false, err
			}
			if name == column {
				return true, rows.Err()
			}
		}
		return false, rows.Err()
	}
	query := "SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_NAME = ? AND COLUMN_NAME = ?"
	switch activeDialect {
	case "postgres":
		query += " AND TABLE_SCHEMA = CURRENT_SCHEMA()"
	case "mysql":
		query += " AND TABLE_SCHEMA = DATABASE()"
	case "mssql":
		query += " AND TABLE_SCHEMA = SCHEMA_NAME()"
	default:
		return false, fmt.Errorf("column introspection is not implemented for database driver %q", activeDialect)
	}
	var count int
	if err := c.QueryRowContext(ctx, query, serverObjectName(table, true), column).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func remoteDatabaseHasData(ctx context.Context, c queryExecutor, dialect string) (bool, error) {
	tables := []string{
		"rate_limits", "rate_limit_events", "audit_log", "scheduler_tasks", "scheduler_history",
		"server_scheduler_state", "backups", "ip_blocks", "app_secrets", "server_stats",
		"server_stat_hours", "pgp_key_metadata", "security_reports", "security_thanks", "owners", "api_tokens",
	}
	for _, table := range tables {
		var exists int
		query := "SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_NAME = ?"
		switch dialect {
		case "postgres":
			query += " AND TABLE_SCHEMA = CURRENT_SCHEMA()"
		case "mysql":
			query += " AND TABLE_SCHEMA = DATABASE()"
		case "mssql":
			query += " AND TABLE_SCHEMA = SCHEMA_NAME()"
		case "libsql":
			query = "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
		default:
			return false, fmt.Errorf("database state inspection is not implemented for %q", dialect)
		}
		if err := c.QueryRowContext(ctx, query, serverObjectName(table, true)).Scan(&exists); err != nil {
			return false, err
		}
		if exists == 0 {
			continue
		}
		var count int64
		if err := c.QueryRowContext(ctx, rewriteDialectQuery("SELECT COUNT(*) FROM "+table, dialect)).Scan(&count); err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func columnType(ctx context.Context, c queryExecutor, table, column string) (string, bool, error) {
	if activeDialect == "" || activeDialect == "sqlite" || activeDialect == "libsql" {
		rows, err := c.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
		if err != nil {
			return "", false, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var ordinal, notNull, primaryKey int
			var name, declaredType string
			var defaultValue sql.NullString
			if err := rows.Scan(&ordinal, &name, &declaredType, &notNull, &defaultValue, &primaryKey); err != nil {
				return "", false, err
			}
			if name == column {
				return declaredType, true, rows.Err()
			}
		}
		return "", false, rows.Err()
	}
	query := "SELECT DATA_TYPE FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_NAME = ? AND COLUMN_NAME = ?"
	switch activeDialect {
	case "postgres":
		query += " AND TABLE_SCHEMA = CURRENT_SCHEMA()"
	case "mysql":
		query += " AND TABLE_SCHEMA = DATABASE()"
	case "mssql":
		query += " AND TABLE_SCHEMA = SCHEMA_NAME()"
	default:
		return "", false, fmt.Errorf("column introspection is not implemented for database driver %q", activeDialect)
	}
	var declaredType string
	err := c.QueryRowContext(ctx, query, serverObjectName(table, true), column).Scan(&declaredType)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return declaredType, err == nil, err
}

func createSchema(ctx context.Context, c queryExecutor) error {
	schema := `
CREATE TABLE IF NOT EXISTS rate_limits (
    key          TEXT PRIMARY KEY,
    count        INTEGER NOT NULL DEFAULT 1,
    window_start INTEGER NOT NULL DEFAULT (strftime('%s', 'now')),
    updated_at   INTEGER NOT NULL DEFAULT (strftime('%s', 'now'))
);
CREATE TABLE IF NOT EXISTS rate_limit_events (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    key          TEXT NOT NULL,
    occurred_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp   INTEGER NOT NULL DEFAULT (strftime('%s', 'now')),
    level       TEXT NOT NULL DEFAULT 'info',
    category    TEXT NOT NULL,
    action      TEXT NOT NULL,
    actor_ip    TEXT,
    target_type TEXT,
    target_id   TEXT,
    details     TEXT,
    success     INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS scheduler_tasks (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    schedule    TEXT NOT NULL,
    last_run    INTEGER,
    next_run    INTEGER,
    last_status TEXT,
    last_error  TEXT,
    run_count   INTEGER NOT NULL DEFAULT 0,
    fail_count  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS scheduler_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     TEXT NOT NULL,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    status      TEXT NOT NULL,
    error       TEXT,
    duration_ms INTEGER
);

CREATE TABLE IF NOT EXISTS backups (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    filename    TEXT NOT NULL UNIQUE,
    filepath    TEXT NOT NULL,
    size_bytes  INTEGER NOT NULL,
    type        TEXT NOT NULL DEFAULT 'auto',
    created_at  INTEGER NOT NULL DEFAULT (strftime('%s', 'now')),
    checksum    TEXT,
    notes       TEXT
);

CREATE TABLE IF NOT EXISTS ip_blocks (
    ip            TEXT PRIMARY KEY,
    cidr          TEXT,
    type          TEXT NOT NULL DEFAULT 'temporary',
    reason        TEXT NOT NULL,
    blocked_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    offense_count INTEGER NOT NULL DEFAULT 1,
    auto_blocked  INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS app_secrets (
    name       TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS server_stats (
    name  TEXT PRIMARY KEY,
    value INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS server_stat_hours (
    hour  INTEGER PRIMARY KEY,
    count INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pgp_key_metadata (
    id                    INTEGER PRIMARY KEY CHECK (id = 1),
    fingerprint           TEXT NOT NULL,
    created_at             DATETIME NOT NULL,
    expires_at             DATETIME NOT NULL,
    last_rotated_at        DATETIME,
    keyservers_published   TEXT NOT NULL DEFAULT '[]',
    revoked                BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE TABLE IF NOT EXISTS security_reports (
    tracking_id     TEXT PRIMARY KEY,
    security_id     TEXT NOT NULL DEFAULT '',
    token_hash      TEXT NOT NULL,
    body_enc        BLOB NOT NULL,
    body_alg        TEXT NOT NULL DEFAULT 'aes-256-gcm',
    contact_enc     BLOB,
    severity        TEXT NOT NULL,
    component       TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'received',
    researcher_comment TEXT NOT NULL DEFAULT '',
    disclosure_date TEXT NOT NULL DEFAULT '',
    credit_pref     TEXT NOT NULL DEFAULT 'no',
    credit_name     TEXT,
    cve_requested   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    token_last_used DATE,
    closed_at       DATETIME
);

CREATE TABLE IF NOT EXISTS security_thanks (
    tracking_id TEXT PRIMARY KEY,
    credit      TEXT NOT NULL,
    severity    TEXT NOT NULL,
    disclosed_on DATE NOT NULL
);

CREATE TABLE IF NOT EXISTS owners (
    id           TEXT PRIMARY KEY,
    created_at   INTEGER NOT NULL DEFAULT (strftime('%s', 'now')),
    last_seen_at INTEGER NOT NULL DEFAULT (strftime('%s', 'now'))
);

CREATE TABLE IF NOT EXISTS api_tokens (
	 id             TEXT PRIMARY KEY,
    owner_id       TEXT NOT NULL REFERENCES owners(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('primary', 'linked')),
    scope          TEXT NOT NULL DEFAULT 'read-write' CHECK (scope IN ('read', 'read-write', 'global')),
    name           TEXT,
    token_hash     TEXT NOT NULL UNIQUE,
    token_prefix   TEXT NOT NULL,
    token_last4    TEXT NOT NULL DEFAULT '',
    token_enc      TEXT NOT NULL,
    created_at     INTEGER NOT NULL DEFAULT (strftime('%s', 'now')),
    rotated_at     INTEGER,
    expires_at     INTEGER,
    last_used_at   INTEGER,
    revoked_at     INTEGER,
    revoked_reason TEXT
);
`
	for _, statement := range strings.Split(schema, ";") {
		statement = strings.TrimSpace(statement)
		if statement == "" {
			continue
		}
		mappedStatement := rewriteDialectQuery(statement, activeDialect)
		if _, err := c.ExecContext(ctx, mappedStatement); err != nil {
			return fmt.Errorf("%s: %w", mappedStatement, err)
		}
	}
	return nil
}

func createSchemaIndexes(ctx context.Context, c queryExecutor) error {
	statements := []string{
		"CREATE INDEX IF NOT EXISTS idx_rate_limits_window ON rate_limits(window_start);",
		"CREATE INDEX IF NOT EXISTS idx_rate_limit_events_key_time ON rate_limit_events(key, occurred_at);",
		"CREATE INDEX IF NOT EXISTS idx_audit_timestamp ON audit_log(timestamp);",
		"CREATE INDEX IF NOT EXISTS idx_audit_category ON audit_log(category);",
		"CREATE INDEX IF NOT EXISTS idx_audit_actor_ip ON audit_log(actor_ip);",
		"CREATE INDEX IF NOT EXISTS idx_audit_target ON audit_log(target_type, target_id);",
		"CREATE INDEX IF NOT EXISTS idx_scheduler_history_task ON scheduler_history(task_id);",
		"CREATE INDEX IF NOT EXISTS idx_scheduler_history_started ON scheduler_history(started_at);",
		"CREATE INDEX IF NOT EXISTS idx_backups_created ON backups(created_at);",
		"CREATE INDEX IF NOT EXISTS idx_ip_blocks_expiry ON ip_blocks(expires_at);",
		"CREATE INDEX IF NOT EXISTS idx_security_reports_status ON security_reports(status, created_at);",
		"CREATE INDEX IF NOT EXISTS idx_security_thanks_disclosed_on ON security_thanks(disclosed_on DESC);",
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_api_tokens_primary ON api_tokens(owner_id) WHERE kind = 'primary' AND revoked_at IS NULL`,
		"CREATE INDEX IF NOT EXISTS idx_api_tokens_hash ON api_tokens(token_hash);",
		"CREATE INDEX IF NOT EXISTS idx_api_tokens_prefix ON api_tokens(token_prefix);",
		"CREATE INDEX IF NOT EXISTS idx_api_tokens_owner ON api_tokens(owner_id);",
		"CREATE INDEX IF NOT EXISTS idx_api_tokens_active ON api_tokens(revoked_at) WHERE revoked_at IS NULL;",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_api_tokens_owner_name ON api_tokens(owner_id, name) WHERE name IS NOT NULL;",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_security_thanks_tracking_id ON security_thanks(tracking_id)",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_app_secrets_name ON app_secrets(name) WHERE name IS NOT NULL",
	}
	if activeDialect == "mysql" {
		for index, statement := range statements {
			if strings.Contains(statement, "idx_api_tokens_primary") {
				statements[index] = "CREATE UNIQUE INDEX IF NOT EXISTS idx_api_tokens_primary ON api_tokens(active_primary_owner)"
				break
			}
		}
	}
	publicID, err := columnExists(ctx, c, "api_tokens", "public_id")
	if err != nil {
		return err
	}
	if publicID {
		statements = append(statements, "CREATE UNIQUE INDEX IF NOT EXISTS idx_api_tokens_public_id ON api_tokens(public_id)")
	}
	for _, statement := range statements {
		if err := ensureSchemaIndex(ctx, c, statement); err != nil {
			return err
		}
	}
	return nil
}

func ensureSchemaIndex(ctx context.Context, c queryExecutor, statement string) error {
	if activeDialect == "" || activeDialect == "sqlite" || activeDialect == "libsql" {
		_, err := c.ExecContext(ctx, statement)
		return err
	}
	fields := strings.Fields(statement)
	indexPosition := 2
	if len(fields) > 1 && strings.EqualFold(fields[1], "UNIQUE") {
		indexPosition = 3
	}
	if len(fields) <= indexPosition+2 || !strings.EqualFold(fields[indexPosition], "IF") || !strings.EqualFold(fields[indexPosition+1], "NOT") || !strings.EqualFold(fields[indexPosition+2], "EXISTS") {
		return errors.New("database schema contains an unrecognized index statement")
	}
	indexName := strings.Trim(fields[indexPosition+3], "`\"[]")
	if len(fields) <= indexPosition+4 || !strings.EqualFold(fields[indexPosition+4], "ON") {
		return errors.New("database schema contains an unrecognized index target")
	}
	tableToken := strings.TrimSuffix(fields[indexPosition+5], ";")
	tableName, _, _ := strings.Cut(tableToken, "(")
	tableName = strings.Trim(tableName, "`\"[]")
	if tableName == "" || indexName == "" {
		return errors.New("database schema contains an empty index name or table")
	}
	indexName = serverObjectName(indexName, true)
	tableName = serverObjectName(tableName, true)
	var query string
	switch activeDialect {
	case "postgres":
		query = "SELECT COUNT(*) FROM pg_indexes WHERE schemaname = CURRENT_SCHEMA() AND indexname = ?"
	case "mysql":
		query = "SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema = DATABASE() AND index_name = ? AND table_name = ?"
	case "mssql":
		query = "SELECT COUNT(*) FROM sys.indexes WHERE name = ? AND object_id = OBJECT_ID(?)"
	default:
		return fmt.Errorf("index idempotency is not implemented for database driver %q", activeDialect)
	}
	var count int
	if activeDialect == "postgres" {
		if err := c.QueryRowContext(ctx, query, indexName).Scan(&count); err != nil {
			return err
		}
	} else if activeDialect == "mysql" {
		if err := c.QueryRowContext(ctx, query, indexName, tableName).Scan(&count); err != nil {
			return err
		}
	} else if err := c.QueryRowContext(ctx, query, indexName, "dbo."+tableName).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	plainStatement := strings.Replace(statement, " IF NOT EXISTS", "", 1)
	_, err := c.ExecContext(ctx, plainStatement)
	return err
}

func ensureColumn(ctx context.Context, c queryExecutor, table, column, definition string) error {
	exists, err := columnExists(ctx, c, table, column)
	if err != nil || exists {
		return err
	}
	_, err = c.ExecContext(ctx, addColumnStatement(activeDialect, table, column, definition))
	if isColumnExistsError(err, activeDialect) {
		return nil
	}
	return err
}

func migrateOwnerTokenPublicIDs(ctx context.Context, c queryExecutor) (string, error) {
	idType, exists, err := columnType(ctx, c, "api_tokens", "id")
	if err != nil {
		return "", err
	}
	idType = strings.ToUpper(strings.TrimSpace(idType))
	if !exists {
		return "", errors.New("api_tokens.id column is missing")
	}
	if idType != "INTEGER" && idType != "INT" {
		return "id", nil
	}
	rows, err := c.QueryContext(ctx, "SELECT id FROM api_tokens WHERE public_id IS NULL OR public_id = '' ORDER BY id")
	if err != nil {
		return "", err
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	for _, id := range ids {
		publicID, err := newUUIDv7(time.Now().UTC())
		if err != nil {
			return "", err
		}
		if _, err := c.ExecContext(ctx, "UPDATE api_tokens SET public_id = ? WHERE id = ?", publicID, id); err != nil {
			return "", err
		}
	}
	return "public_id", nil
}

func detectOwnerTokenIDColumn(ctx context.Context, c *sql.DB) (string, error) {
	legacyID, err := columnExists(ctx, c, "api_tokens", "public_id")
	if err != nil {
		return "", err
	}
	if legacyID {
		return "public_id", nil
	}
	return "id", nil
}

func newUUIDv7(now time.Time) (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[6:]); err != nil {
		return "", err
	}
	stamp := uint64(now.UTC().UnixMilli())
	for i := 5; i >= 0; i-- {
		value[i] = byte(stamp)
		stamp >>= 8
	}
	value[6] = value[6]&0x0f | 0x70
	value[8] = value[8]&0x3f | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

// InstallationSecret returns the persistent 32-byte installation secret,
// generating and storing it on first use.
func InstallationSecret() ([]byte, error) {
	mu.RLock()
	reader := readConn
	if reader == nil {
		mu.RUnlock()
		return nil, fmt.Errorf("database is not initialized")
	}
	mu.RUnlock()

	ctx, cancel := readCtx()
	defer cancel()
	var encoded string
	err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", "installation_secret").Scan(&encoded)
	if err == nil {
		secret, decodeErr := base64.StdEncoding.DecodeString(encoded)
		if decodeErr != nil || len(secret) != 32 {
			return nil, fmt.Errorf("stored installation secret is invalid")
		}
		return secret, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	candidate := base64.StdEncoding.EncodeToString(secret)
	writeContext, writeCancel := writeCtx()
	defer writeCancel()
	if err := Write(writeContext, func(tx Transaction) error {
		_, err := tx.ExecContext(writeContext, "INSERT INTO app_secrets(name, value, updated_at) VALUES(?, ?, ?) ON CONFLICT(name) DO NOTHING", "installation_secret", candidate, time.Now().UTC().Format(time.RFC3339))
		return err
	}); err != nil {
		return nil, err
	}
	if err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", "installation_secret").Scan(&encoded); err != nil {
		return nil, err
	}
	secret, err = base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(secret) != 32 {
		return nil, fmt.Errorf("stored installation secret is invalid")
	}
	return secret, nil
}

// InstallationSecretCandidates returns the current secret and, during its
// grace period, the immediately previous secret for validating live HMACs.
func InstallationSecretCandidates(now time.Time) ([][]byte, error) {
	return ApplicationSecretCandidates("installation_secret", now)
}

// ApplicationSecretCandidates returns a generated secret and its previous
// value while the recorded grace period remains active.
func ApplicationSecretCandidates(name string, now time.Time) ([][]byte, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if name != "installation_secret" && name != "cookie_signing_key" && name != "csrf_token_secret" {
		return nil, errors.New("unknown application secret")
	}
	mu.RLock()
	reader := readConn
	mu.RUnlock()
	if reader == nil {
		return nil, errors.New("database is not initialized")
	}
	ctx, cancel := readCtx()
	defer cancel()
	var current, previous, previousUntil string
	if err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", name).Scan(&current); err != nil {
		return nil, err
	}
	candidates := make([][]byte, 0, 2)
	decode := func(encoded string) error {
		value, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(value) != 32 {
			return errors.New("stored installation secret is invalid")
		}
		candidates = append(candidates, value)
		return nil
	}
	if err := decode(current); err != nil {
		return nil, err
	}
	err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", name+"_previous").Scan(&previous)
	if err == sql.ErrNoRows {
		return candidates, nil
	}
	if err != nil {
		return nil, err
	}
	if err := reader.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", name+"_previous_until").Scan(&previousUntil); err != nil {
		return nil, err
	}
	expires, err := time.Parse(time.RFC3339, previousUntil)
	if err != nil {
		return nil, errors.New("stored installation secret grace period is invalid")
	}
	if now.Before(expires) {
		if err := decode(previous); err != nil {
			return nil, err
		}
	}
	return candidates, nil
}

// RotateInstallationSecret atomically saves the old value and grace deadline,
// then advances the current value.
func RotateInstallationSecret(next []byte, now time.Time) error {
	if len(next) != 32 {
		return errors.New("installation secret must be 32 bytes")
	}
	if _, err := InstallationSecret(); err != nil {
		return err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	encodedNext := base64.StdEncoding.EncodeToString(next)
	ctx, cancel := writeCtx()
	defer cancel()
	return Write(ctx, func(tx Transaction) error {
		var current string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", "installation_secret").Scan(&current); err != nil {
			return err
		}
		var until string
		err := tx.QueryRowContext(ctx, "SELECT value FROM app_secrets WHERE name = ?", "installation_secret_previous_until").Scan(&until)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			expires, parseErr := time.Parse(time.RFC3339, until)
			if parseErr != nil {
				return errors.New("stored installation secret grace period is invalid")
			}
			if now.Before(expires) {
				return errors.New("installation secret rotation is already in progress")
			}
		}
		nowText := now.UTC().Format(time.RFC3339)
		expiresText := now.Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
		for name, value := range map[string]string{
			"installation_secret_previous":       current,
			"installation_secret_previous_until": expiresText,
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_secrets(name, value, updated_at) VALUES(?, ?, ?)
				ON CONFLICT(name) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, name, value, nowText); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE app_secrets SET value = ?, updated_at = ? WHERE name = ? AND value = ?", encodedNext, nowText, "installation_secret", current)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			if err != nil {
				return err
			}
			return errors.New("installation secret changed during rotation")
		}
		return nil
	})
}

// SaveSecurityReport stores report metadata and ciphertext without plaintext.
func SaveSecurityReport(trackingID, securityID, tokenHash string, bodyEnc []byte, bodyAlg string, contactEnc []byte, severity, component, creditPref, creditName string, cveRequested bool) error {
	securityReportMu.Lock()
	defer securityReportMu.Unlock()
	ctx, cancel := writeCtx()
	defer cancel()
	var storedCreditName interface{}
	if creditName != "" {
		storedCreditName = creditName
	}
	return Write(ctx, func(tx Transaction) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO security_reports
	(tracking_id, security_id, token_hash, body_enc, body_alg, contact_enc, severity, component, credit_pref, credit_name, cve_requested)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, trackingID, securityID, tokenHash, bodyEnc, bodyAlg, contactEnc, severity, component, creditPref, storedCreditName, cveRequested)
		return err
	})
}

// ClaimSecurityReportStatus validates the emailed token and permits one status
// page view per UTC day for each report.
func ClaimSecurityReportStatus(trackingID, tokenHash, utcDay string) (string, string, string, error) {
	ctx, cancel := writeCtx()
	defer cancel()
	var status, comment, disclosureDate, lastDay string
	var closedAt sql.NullTime
	err := Write(ctx, func(tx Transaction) error {
		if err := tx.QueryRowContext(ctx, `SELECT status, researcher_comment, disclosure_date, COALESCE(token_last_used, ''), closed_at
FROM security_reports WHERE tracking_id = ? AND token_hash = ?`, trackingID, tokenHash).Scan(&status, &comment, &disclosureDate, &lastDay, &closedAt); err != nil {
			return err
		}
		if lastDay == utcDay {
			return fmt.Errorf("status link already used today")
		}
		if closedAt.Valid && time.Since(closedAt.Time) > 30*24*time.Hour {
			return fmt.Errorf("status link expired")
		}
		result, err := tx.ExecContext(ctx, "UPDATE security_reports SET token_last_used = ? WHERE tracking_id = ? AND token_hash = ? AND COALESCE(token_last_used, '') <> ?", utcDay, trackingID, tokenHash, utcDay)
		if err != nil {
			return err
		}
		claimed, err := result.RowsAffected()
		if err != nil || claimed != 1 {
			return fmt.Errorf("status link already used today")
		}
		return nil
	})
	if err != nil {
		return "", "", "", err
	}
	return status, comment, disclosureDate, nil
}

type SecurityThanksEntry struct {
	Credit   string `json:"credit"`
	Date     string `json:"date"`
	Severity string `json:"severity"`
}

func ListSecurityThanks() ([]SecurityThanksEntry, error) {
	mu.RLock()
	defer mu.RUnlock()
	if conn == nil {
		return []SecurityThanksEntry{}, nil
	}
	ctx, cancel := readCtx()
	defer cancel()
	rows, err := readConn.QueryContext(ctx, `SELECT credit, disclosed_on, severity FROM security_thanks ORDER BY disclosed_on DESC, tracking_id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list security acknowledgments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	entries := make([]SecurityThanksEntry, 0)
	for rows.Next() {
		var entry SecurityThanksEntry
		if err := rows.Scan(&entry.Credit, &entry.Date, &entry.Severity); err != nil {
			return nil, fmt.Errorf("scan security acknowledgment: %w", err)
		}
		if disclosed, err := time.Parse(time.RFC3339, entry.Date); err == nil {
			entry.Date = disclosed.UTC().Format("2006-01-02")
		} else if len(entry.Date) > len("2006-01-02") {
			entry.Date = entry.Date[:len("2006-01-02")]
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read security acknowledgments: %w", err)
	}
	return entries, nil
}
