package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/tursodatabase/libsql-client-go/libsql"
)

type queryObserver func(operation, table string, duration time.Duration, err error)
type debugQueryObserver func(query string, argCount int, rows int64, duration time.Duration, err error)
type debugCacheObserver func(operation, key string, hit bool, duration time.Duration)
type cacheMetricsObserver func(cache string, hit bool)
type cacheEvictionObserver func(cache string, count uint64)

var (
	observerMu        sync.RWMutex
	observer          queryObserver
	debugObserver     debugQueryObserver
	debugCache        debugCacheObserver
	cacheMetrics      cacheMetricsObserver
	cacheEvictions    cacheEvictionObserver
	writeObserver     func(time.Duration, bool)
	metricsDriverMu   sync.Mutex
	metricsDriverMap  = map[string]string{}
	metricsDB         = registerMetricsDriver()
	cacheReaderDriver = registerCacheReaderDriver()
)

// SetWriteObserver installs the callback for bounded SQLite write wait metrics.
func SetWriteObserver(callback func(time.Duration, bool)) {
	observerMu.Lock()
	writeObserver = callback
	observerMu.Unlock()
}

// SetDebugQueryObserver installs a debug-only SQL statement observer. It
// reports argument count rather than values so credentials and user data are
// not copied into logs.
func SetDebugQueryObserver(callback func(query string, argCount int, rows int64, duration time.Duration, err error)) {
	observerMu.Lock()
	debugObserver = callback
	observerMu.Unlock()
}

// SetDebugCacheObserver installs a debug-only cache operation observer.
func SetDebugCacheObserver(callback func(operation, key string, hit bool, duration time.Duration)) {
	observerMu.Lock()
	debugCache = callback
	observerMu.Unlock()
}

// SetCacheMetricsObserver installs the production cache hit/miss callback.
func SetCacheMetricsObserver(callback func(cache string, hit bool)) {
	observerMu.Lock()
	cacheMetrics = callback
	observerMu.Unlock()
}

// SetCacheEvictionObserver installs the production cache eviction callback.
func SetCacheEvictionObserver(callback func(cache string, count uint64)) {
	observerMu.Lock()
	cacheEvictions = callback
	observerMu.Unlock()
}

// CacheMetricsSnapshot reports bounded item and byte counts for active caches.
func CacheMetricsSnapshot() []CacheMetricSnapshot {
	snapshots := make([]CacheMetricSnapshot, 0, 2)
	size, bytes := rateLimitFallbackSnapshot()
	snapshots = append(snapshots, CacheMetricSnapshot{Cache: "rate_limit", Size: size, Bytes: bytes})
	mu.RLock()
	cache := localCache
	mu.RUnlock()
	if cache != nil {
		if snapshot, ok := cache.metricsSnapshot(); ok {
			snapshots = append(snapshots, snapshot)
		}
	}
	return snapshots
}

// CacheMetricSnapshot contains a cache's bounded public metrics values.
type CacheMetricSnapshot struct {
	Cache string
	Size  int64
	Bytes int64
}

func observeCache(operation, query string, hit bool, start time.Time) {
	_, table := queryLabels(query)
	observeCacheLabel(operation, table, hit, start)
}

func observeCacheLabel(operation, key string, hit bool, start time.Time) {
	observerMu.RLock()
	callback := debugCache
	metricsCallback := cacheMetrics
	observerMu.RUnlock()
	if callback != nil {
		callback(operation, key, hit, time.Since(start))
	}
	if metricsCallback != nil {
		cache := "remote_db"
		if strings.HasPrefix(operation, "rate_limit") {
			cache = "rate_limit"
		}
		metricsCallback(cache, hit)
	}
}

func observeCacheEvictions(cache string, count uint64) {
	if count == 0 {
		return
	}
	observerMu.RLock()
	callback := cacheEvictions
	observerMu.RUnlock()
	if callback != nil {
		callback(cache, count)
	}
}

func recordWriteWait(wait time.Duration, busy bool) {
	observerMu.RLock()
	callback := writeObserver
	observerMu.RUnlock()
	if callback != nil {
		callback(wait, busy)
	}
}

func registerMetricsDriver() string {
	return registerMetricsDriverFor("sqlite")
}

func registerMetricsDriverFor(driverName string) string {
	metricsDriverMu.Lock()
	defer metricsDriverMu.Unlock()
	if name := metricsDriverMap[driverName]; name != "" {
		return name
	}
	dialect := ResolveDialect(driverName)
	sqlDriver := dialect.SQLDriver
	if sqlDriver == "" {
		sqlDriver = driverName
	}
	base, err := sql.Open(sqlDriver, ":memory:")
	if err != nil {
		return sqlDriver
	}
	driverImpl := base.Driver()
	_ = base.Close()
	name := driverName + "-metrics"
	sql.Register(name, &instrumentedDriver{base: driverImpl, prefix: dialect.Name != "sqlite", dialect: dialect.Name})
	metricsDriverMap[driverName] = name
	return name
}

func registerCacheReaderDriver() string {
	base, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "sqlite"
	}
	driverImpl := base.Driver()
	_ = base.Close()
	const name = "sqlite-cache-metrics"
	sql.Register(name, &instrumentedDriver{base: driverImpl, cacheReader: true})
	return name
}

// SetQueryObserver installs the low-cardinality database metrics callback.
func SetQueryObserver(callback func(operation, table string, duration time.Duration, err error)) {
	observerMu.Lock()
	observer = callback
	observerMu.Unlock()
}

func observeQuery(query string, argCount int, start time.Time, err error) {
	observeQueryMetrics(query, start, err)
	observeDebugQuery(query, argCount, -1, start, err)
}

func observeQueryMetrics(query string, start time.Time, err error) {
	observerMu.RLock()
	callback := observer
	observerMu.RUnlock()
	if callback != nil {
		operation, table := queryLabels(query)
		callback(operation, table, time.Since(start), err)
	}
}

func observeDebugQuery(query string, argCount int, rows int64, start time.Time, err error) {
	observerMu.RLock()
	debugCallback := debugObserver
	observerMu.RUnlock()
	if debugCallback != nil {
		debugCallback(query, argCount, rows, time.Since(start), err)
	}
}

func observeDebugRows(rows driver.Rows, query string, argCount int, start time.Time) driver.Rows {
	observerMu.RLock()
	callback := debugObserver
	observerMu.RUnlock()
	if callback == nil || rows == nil {
		return rows
	}
	return &debugObservedRows{Rows: rows, query: query, argCount: argCount, start: start}
}

type debugObservedRows struct {
	driver.Rows
	query    string
	argCount int
	start    time.Time
	count    int64
	once     sync.Once
}

func (rows *debugObservedRows) Next(destination []driver.Value) error {
	err := rows.Rows.Next(destination)
	if err == nil {
		rows.count++
	} else {
		rows.finish(err)
	}
	return err
}

func (rows *debugObservedRows) Close() error {
	err := rows.Rows.Close()
	rows.finish(err)
	return err
}

func (rows *debugObservedRows) finish(err error) {
	if errors.Is(err, io.EOF) {
		err = nil
	}
	rows.once.Do(func() { observeDebugQuery(rows.query, rows.argCount, rows.count, rows.start, err) })
}

func queryLabels(query string) (string, string) {
	fields := strings.Fields(strings.TrimSpace(query))
	if len(fields) == 0 {
		return "select", "unknown"
	}
	operation := strings.ToLower(fields[0])
	if operation == "with" {
		upper := strings.ToUpper(query)
		if strings.Contains(upper, "INSERT") {
			operation = "insert"
		} else if strings.Contains(upper, "UPDATE") {
			operation = "update"
		} else if strings.Contains(upper, "DELETE") {
			operation = "delete"
		} else {
			operation = "select"
		}
	}
	if operation == "replace" {
		operation = "insert"
	}
	if operation != "select" && operation != "insert" && operation != "update" && operation != "delete" {
		return "select", "unknown"
	}
	upper := strings.ToUpper(query)
	keywords := []string{"FROM", "INTO", "UPDATE", "JOIN"}
	for _, keyword := range keywords {
		index := strings.Index(upper, keyword+" ")
		if index < 0 {
			continue
		}
		rest := strings.Fields(query[index+len(keyword):])
		if len(rest) > 0 {
			table := strings.Trim(rest[0], "`\"[](),")
			if dot := strings.LastIndexByte(table, '.'); dot >= 0 {
				table = table[dot+1:]
			}
			if table != "" {
				return operation, strings.ToLower(table)
			}
		}
	}
	return operation, "unknown"
}

func QueryErrorType(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timeout"
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "constraint") {
		if strings.Contains(message, "unique") || strings.Contains(message, "duplicate") {
			return "duplicate"
		}
		return "constraint"
	}
	if strings.Contains(message, "connection") || strings.Contains(message, "closed") || strings.Contains(message, "i/o") {
		return "connection"
	}
	return "other"
}

type instrumentedDriver struct {
	base        driver.Driver
	prefix      bool
	cacheReader bool
	dialect     string
}

var postgresStrftimeCall = regexp.MustCompile(`(?i)^strftime\('%s',\s*('now'|[a-z_][a-z0-9_.]*)\s*\)`)
var postgresAutoincrementColumn = regexp.MustCompile(`(?i)^INTEGER\s+PRIMARY\s+KEY\s+AUTOINCREMENT\b`)
var mysqlOnConflictUpdate = regexp.MustCompile(`(?is)\s+ON\s+CONFLICT\s*\([^)]*\)\s+DO\s+UPDATE\s+SET\s+(.+?)\s*;?\s*$`)
var mysqlOnConflictNothing = regexp.MustCompile(`(?is)\s+ON\s+CONFLICT\s*\(([^)]*)\)\s+DO\s+NOTHING\s*;?\s*$`)
var mysqlExcludedColumn = regexp.MustCompile(`(?i)\bexcluded\.([a-z_][a-z0-9_]*)`)
var mysqlStrftimeCall = regexp.MustCompile(`(?i)^strftime\('%s',\s*('now'|'[^']*'|[a-z_][a-z0-9_.]*)\s*\)`)
var mysqlAutoincrementColumn = regexp.MustCompile(`(?i)^INTEGER\s+PRIMARY\s+KEY\s+AUTOINCREMENT\b`)
var mysqlTextPrimaryKey = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s+TEXT\s+PRIMARY\s+KEY\b`)
var mysqlTextForeignKey = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s+TEXT\s+NOT\s+NULL\s+REFERENCES\b`)
var mysqlIndexTarget = regexp.MustCompile(`(?is)\bON\s+([a-z_][a-z0-9_]*)\s*\(([^)]*)\)(?:\s+WHERE\s+.+?)?\s*;?\s*$`)
var mssqlStrftimeCall = regexp.MustCompile(`(?i)^strftime\('%s',\s*('now'|'[^']*'|[a-z_][a-z0-9_.]*)\s*\)`)
var mssqlAutoincrementColumn = regexp.MustCompile(`(?i)^INTEGER\s+PRIMARY\s+KEY\s+AUTOINCREMENT\b`)
var mssqlTextPrimaryKey = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s+TEXT\s+PRIMARY\s+KEY\b`)
var mssqlTextForeignKey = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s+TEXT\s+NOT\s+NULL\s+REFERENCES\b`)
var mssqlIndexedText = regexp.MustCompile(`(?i)\b(key|category|actor_ip|target_type|target_id|task_id|filename|ip|status|owner_id|token_hash|token_prefix|name|public_id)\s+TEXT\b`)
var mssqlValuesUpsert = regexp.MustCompile(`(?is)^\s*INSERT\s+INTO\s+([a-z_][a-z0-9_]*)\s*\(([^)]*)\)\s*VALUES\s*\(([^)]*)\)\s*ON\s+CONFLICT\s*\(([^)]*)\)\s+DO\s+(NOTHING|UPDATE\s+SET\s+(.+?))\s*;?\s*$`)
var mssqlExcludedColumn = regexp.MustCompile(`(?i)\bexcluded\.([a-z_][a-z0-9_]*)`)

func rewriteMySQLQuery(query string) string {
	query = rewriteMySQLTypesAndTime(query)
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "CREATE ") && strings.Contains(strings.ToUpper(query), " INDEX ") {
		query = rewriteMySQLIndex(query)
	}
	if match := mysqlOnConflictUpdate.FindStringSubmatchIndex(query); match != nil {
		assignments := mysqlExcludedColumn.ReplaceAllString(query[match[2]:match[3]], "VALUES($1)")
		return query[:match[0]] + " ON DUPLICATE KEY UPDATE " + assignments
	}
	if match := mysqlOnConflictNothing.FindStringSubmatch(query); match != nil {
		keys := strings.Split(match[1], ",")
		column := strings.TrimSpace(keys[0])
		if column == "" {
			return query
		}
		return mysqlOnConflictNothing.ReplaceAllString(query, " ON DUPLICATE KEY UPDATE "+column+" = "+column)
	}
	return query
}

func rewriteMySQLIndex(query string) string {
	match := mysqlIndexTarget.FindStringSubmatchIndex(query)
	if match == nil {
		return query
	}
	columns := strings.Split(query[match[4]:match[5]], ",")
	indexedText := map[string]bool{
		"key": true, "category": true, "actor_ip": true, "target_type": true,
		"target_id": true, "task_id": true, "filename": true, "ip": true,
		"status": true, "owner_id": true, "token_hash": true, "token_prefix": true,
		"name": true, "public_id": true,
	}
	for index, column := range columns {
		parts := strings.Fields(strings.TrimSpace(column))
		if len(parts) == 0 {
			continue
		}
		name := strings.Trim(parts[0], "`\"[]")
		if indexedText[strings.ToLower(name)] {
			parts[0] += "(191)"
			columns[index] = strings.Join(parts, " ")
		}
	}
	replacement := "ON " + query[match[2]:match[3]] + "(" + strings.Join(columns, ", ") + ")"
	if strings.HasSuffix(strings.TrimSpace(query), ";") {
		replacement += ";"
	}
	return query[:match[0]] + replacement
}

func rewriteMySQLTypesAndTime(query string) string {
	query = mysqlTextPrimaryKey.ReplaceAllString(query, "$1 VARCHAR(191) PRIMARY KEY")
	query = mysqlTextForeignKey.ReplaceAllString(query, "$1 VARCHAR(191) NOT NULL REFERENCES")
	upperQuery := strings.ToUpper(strings.TrimSpace(query))
	isDDL := strings.HasPrefix(upperQuery, "CREATE TABLE ") || strings.HasPrefix(upperQuery, "ALTER TABLE ")
	var out strings.Builder
	out.Grow(len(query) + 24)
	for i := 0; i < len(query); {
		if query[i] == '\'' || query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			out.WriteByte(query[i])
			i++
			for i < len(query) {
				out.WriteByte(query[i])
				if query[i] == close {
					i++
					break
				}
				i++
			}
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			start := i
			i += 2
			for i+1 < len(query) && (query[i] != '*' || query[i+1] != '/') {
				i++
			}
			if i+1 < len(query) {
				i += 2
			}
			out.WriteString(query[start:i])
			continue
		}
		if match := mysqlStrftimeCall.FindStringSubmatchIndex(query[i:]); match != nil {
			value := query[i+match[2] : i+match[3]]
			if strings.EqualFold(value, "'now'") {
				out.WriteString("UNIX_TIMESTAMP()")
			} else {
				out.WriteString("UNIX_TIMESTAMP(")
				out.WriteString(value)
				out.WriteByte(')')
			}
			i += match[1]
			continue
		}
		if match := mysqlAutoincrementColumn.FindStringIndex(query[i:]); match != nil {
			out.WriteString("BIGINT AUTO_INCREMENT PRIMARY KEY")
			i += match[1]
			continue
		}
		if isSQLIdentifierStart(query[i]) {
			start := i
			i++
			for i < len(query) && isSQLIdentifierContinue(query[i]) {
				i++
			}
			token := query[start:i]
			switch strings.ToUpper(token) {
			case "BLOB":
				out.WriteString("LONGBLOB")
			case "INTEGER":
				if isDDL {
					out.WriteString("BIGINT")
				} else {
					out.WriteString(token)
				}
			case "KEY":
				prior := strings.ToUpper(strings.TrimSpace(out.String()))
				if strings.HasSuffix(prior, "PRIMARY") || strings.HasSuffix(prior, "FOREIGN") || strings.HasSuffix(prior, "DUPLICATE") {
					out.WriteString(token)
				} else {
					out.WriteString("`key`")
				}
			default:
				out.WriteString(token)
			}
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func rewritePostgresQuery(query string) string {
	var out strings.Builder
	out.Grow(len(query) + 24)
	upperQuery := strings.ToUpper(strings.TrimSpace(query))
	isDDL := strings.HasPrefix(upperQuery, "CREATE TABLE ") || strings.HasPrefix(upperQuery, "CREATE TABLE IF NOT EXISTS ") || strings.HasPrefix(upperQuery, "ALTER TABLE ")
	isCast := strings.Contains(upperQuery, "CAST(")
	for i := 0; i < len(query); {
		if query[i] == '\'' || query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			out.WriteByte(query[i])
			i++
			for i < len(query) {
				out.WriteByte(query[i])
				if query[i] == close {
					i++
					if i < len(query) && query[i] == close && open != '[' {
						out.WriteByte(query[i])
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			start := i
			i += 2
			for i+1 < len(query) && (query[i] != '*' || query[i+1] != '/') {
				i++
			}
			if i+1 < len(query) {
				i += 2
			}
			out.WriteString(query[start:i])
			continue
		}
		if match := postgresStrftimeCall.FindStringSubmatchIndex(query[i:]); match != nil {
			valueStart, valueEnd := i+match[2], i+match[3]
			value := query[valueStart:valueEnd]
			if strings.EqualFold(value, "'now'") {
				out.WriteString("EXTRACT(EPOCH FROM NOW())::bigint")
			} else {
				out.WriteString("EXTRACT(EPOCH FROM ")
				out.WriteString(value)
				out.WriteString("::timestamp)::bigint")
			}
			i += match[1]
			continue
		}
		if match := postgresAutoincrementColumn.FindStringIndex(query[i:]); match != nil {
			out.WriteString("BIGSERIAL PRIMARY KEY")
			i += match[1]
			continue
		}
		if isSQLIdentifierStart(query[i]) {
			start := i
			i++
			for i < len(query) && isSQLIdentifierContinue(query[i]) {
				i++
			}
			token := query[start:i]
			switch strings.ToUpper(token) {
			case "INTEGER":
				if isDDL || isCast {
					out.WriteString("BIGINT")
				} else {
					out.WriteString(token)
				}
			case "DATETIME":
				if isDDL {
					out.WriteString("TIMESTAMP")
				} else {
					out.WriteString(token)
				}
			case "BLOB":
				if isDDL {
					out.WriteString("BYTEA")
				} else {
					out.WriteString(token)
				}
			default:
				out.WriteString(token)
			}
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func (d *instrumentedDriver) Open(name string) (driver.Conn, error) {
	conn, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return &instrumentedConn{Conn: conn, prefix: d.prefix, cacheReader: d.cacheReader, dialect: d.dialect}, nil
}

type instrumentedConn struct {
	driver.Conn
	prefix      bool
	cacheReader bool
	dialect     string
	refresh     func(context.Context)
	txMu        sync.Mutex
	txState     *instrumentedTxState
}

type instrumentedTxState struct {
	wrote bool
}

type instrumentedTx struct {
	driver.Tx
	conn  *instrumentedConn
	state *instrumentedTxState
	ctx   context.Context
}

type legacyConnBeginner interface {
	Begin() (driver.Tx, error)
}

func (c *instrumentedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *instrumentedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	var tx driver.Tx
	var err error
	if beginner, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, err = beginner.BeginTx(ctx, opts)
	} else {
		legacyBeginner, ok := c.Conn.(legacyConnBeginner)
		if !ok {
			return nil, errors.New("database driver does not support legacy transactions")
		}
		tx, err = legacyBeginner.Begin()
	}
	if err != nil {
		return nil, err
	}
	state := &instrumentedTxState{}
	c.txMu.Lock()
	c.txState = state
	c.txMu.Unlock()
	return &instrumentedTx{Tx: tx, conn: c, state: state, ctx: ctx}, nil
}

func (c *instrumentedConn) noteWrite(ctx context.Context, query string) {
	if !c.prefix || !queryWrites(query) {
		return
	}
	c.txMu.Lock()
	if c.txState != nil {
		c.txState.wrote = true
		c.txMu.Unlock()
		return
	}
	c.txMu.Unlock()
	c.refreshCache(ctx)
}

func (c *instrumentedConn) finishTransaction(state *instrumentedTxState, committed bool, ctx context.Context) {
	c.txMu.Lock()
	if c.txState != state {
		c.txMu.Unlock()
		return
	}
	wrote := state.wrote
	c.txState = nil
	c.txMu.Unlock()
	if committed && wrote {
		c.refreshCache(ctx)
	}
}

func (c *instrumentedConn) refreshCache(ctx context.Context) {
	if c.refresh != nil {
		c.refresh(ctx)
		return
	}
	if localCache != nil {
		localCache.refreshAfterWrite(ctx)
	}
}

func (tx *instrumentedTx) Commit() error {
	err := tx.Tx.Commit()
	tx.conn.finishTransaction(tx.state, err == nil, tx.ctx)
	return err
}

func (tx *instrumentedTx) Rollback() error {
	err := tx.Tx.Rollback()
	tx.conn.finishTransaction(tx.state, false, tx.ctx)
	return err
}

func (c *instrumentedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	execer, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	result, err := execer.ExecContext(ctx, rewriteDialectQuery(query, c.dialect), args)
	observeQuery(query, len(args), start, err)
	if err == nil {
		c.noteWrite(ctx, query)
	}
	return result, err
}

func (c *instrumentedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.cacheReader && localCache != nil && localCache.isExpired() {
		start := time.Now()
		if rows, err := localCache.freshRemoteQuery(ctx, query, args); err == nil {
			observeCache("refresh", query, false, start)
			return observeDebugRows(rows, query, len(args), start), nil
		} else {
			observeCache("refresh", query, false, start)
			observeDebugQuery(query, len(args), 0, start, err)
			return nil, err
		}
	}
	start := time.Now()
	queryer, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	rows, err := queryer.QueryContext(ctx, rewriteDialectQuery(query, c.dialect), args)
	observeQueryMetrics(query, start, err)
	if err != nil {
		observeDebugQuery(query, len(args), 0, start, err)
	}
	if err != nil && c.prefix && localCache != nil {
		cacheStart := time.Now()
		if cached, cacheErr := localCache.fallbackQuery(ctx, query, args); cacheErr == nil {
			observeCache("fallback", query, true, cacheStart)
			return observeDebugRows(cached, query, len(args), start), nil
		} else {
			observeCache("fallback", query, false, cacheStart)
		}
	}
	if err == nil && c.cacheReader && localCache != nil {
		cacheStart := time.Now()
		rows = localCache.readThrough(rows, ctx, query, args)
		observeCache("read_through", query, false, cacheStart)
	}
	if err == nil {
		rows = observeDebugRows(rows, query, len(args), start)
	}
	return rows, err
}

func (c *instrumentedConn) Prepare(query string) (driver.Stmt, error) {
	mapped := rewriteDialectQuery(query, c.dialect)
	stmt, err := c.Conn.Prepare(mapped)
	if err != nil {
		return nil, err
	}
	return &instrumentedStmt{Stmt: stmt, query: query, prefix: c.prefix, cacheReader: c.cacheReader, conn: c}, nil
}

// serverObjectName is the single local/remote database identifier mapping function.
func serverObjectName(name string, prefix bool) string {
	if !prefix || strings.HasPrefix(name, "srv_") {
		return name
	}
	switch strings.ToLower(name) {
	case "rate_limits", "idx_rate_limits_window", "rate_limit_events", "idx_rate_limit_events_key_time",
		"audit_log", "idx_audit_timestamp", "idx_audit_category", "idx_audit_actor_ip", "idx_audit_target",
		"scheduler_tasks", "scheduler_history", "idx_scheduler_history_task", "idx_scheduler_history_started", "server_scheduler_state",
		"server_stats", "server_stat_hours",
		"backups", "idx_backups_created", "ip_blocks", "idx_ip_blocks_expiry", "app_secrets", "idx_app_secrets_name", "pgp_key_metadata",
		"security_reports", "idx_security_reports_status", "security_thanks", "idx_security_thanks_disclosed_on",
		"idx_security_thanks_tracking_id", "owners", "api_tokens", "idx_api_tokens_primary", "idx_api_tokens_hash",
		"idx_api_tokens_prefix", "idx_api_tokens_owner", "idx_api_tokens_active", "idx_api_tokens_owner_name", "idx_api_tokens_public_id":
		return "srv_" + name
	default:
		return name
	}
}

// mapServerIdentifiers prefixes known table/index identifiers for remote engines while
// leaving string literals and comments untouched.
func mapServerIdentifiers(query string, prefix bool) string {
	if !prefix || query == "" {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	for i := 0; i < len(query); {
		if query[i] == '\'' {
			start := i
			i++
			for i < len(query) {
				if query[i] == '\'' {
					i++
					if i < len(query) && query[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			start := i
			i += 2
			for i+1 < len(query) && (query[i] != '*' || query[i+1] != '/') {
				i++
			}
			if i+1 < len(query) {
				i += 2
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			start := i
			i++
			nameStart := i
			for i < len(query) && query[i] != close {
				i++
			}
			name := query[nameStart:i]
			if i < len(query) {
				i++
			}
			mapped := serverObjectName(name, prefix)
			out.WriteByte(open)
			out.WriteString(mapped)
			if i > start+len(name)+1 {
				out.WriteByte(close)
			}
			continue
		}
		if isSQLIdentifierStart(query[i]) {
			start := i
			i++
			for i < len(query) && isSQLIdentifierContinue(query[i]) {
				i++
			}
			out.WriteString(serverObjectName(query[start:i], prefix))
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func rewriteDialectQuery(query, dialect string) string {
	if query == "" {
		return query
	}
	dialect = normalizeDatabaseDriver(dialect)
	if dialect == "mysql" {
		query = rewriteMySQLQuery(query)
	}
	if dialect == "postgres" {
		query = rewritePostgresQuery(query)
	}
	if dialect == "mssql" {
		query = rewriteMSSQLQuery(query)
	}
	query = mapServerIdentifiers(query, dialect != "" && dialect != "sqlite")
	if dialect == "mssql" {
		query = qualifyMSSQLTables(query)
	}
	if dialect != "postgres" && dialect != "mssql" {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	parameter := 0
	for i := 0; i < len(query); {
		if query[i] == '\'' || query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			out.WriteByte(query[i])
			i++
			for i < len(query) {
				out.WriteByte(query[i])
				if query[i] == close {
					i++
					if i < len(query) && query[i] == close && open != '[' {
						out.WriteByte(query[i])
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			start := i
			i += 2
			for i+1 < len(query) && (query[i] != '*' || query[i+1] != '/') {
				i++
			}
			if i+1 < len(query) {
				i += 2
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '?' {
			parameter++
			if dialect == "postgres" {
				out.WriteByte('$')
			} else {
				out.WriteString("@p")
			}
			out.WriteString(strconv.Itoa(parameter))
			i++
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func qualifyMSSQLTables(query string) string {
	tables := map[string]bool{}
	for _, table := range []string{
		"rate_limits", "rate_limit_events", "audit_log", "scheduler_tasks", "scheduler_history", "server_scheduler_state",
		"backups", "ip_blocks", "app_secrets", "server_stats", "server_stat_hours", "pgp_key_metadata",
		"security_reports", "security_thanks", "owners", "api_tokens",
	} {
		tables[strings.ToLower(serverObjectName(table, true))] = true
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	for i := 0; i < len(query); {
		if query[i] == '\'' || query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			start := i
			i++
			for i < len(query) {
				if query[i] == close {
					i++
					if i < len(query) && query[i] == close && open != '[' {
						i++
						continue
					}
					break
				}
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if isSQLIdentifierStart(query[i]) {
			start := i
			i++
			for i < len(query) && isSQLIdentifierContinue(query[i]) {
				i++
			}
			token := query[start:i]
			out.WriteString(token)
			if strings.EqualFold(token, "FROM") || strings.EqualFold(token, "JOIN") || strings.EqualFold(token, "INTO") || strings.EqualFold(token, "UPDATE") || strings.EqualFold(token, "REFERENCES") || strings.EqualFold(token, "ON") {
				spaceStart := i
				for i < len(query) && (query[i] == ' ' || query[i] == '\n' || query[i] == '\t' || query[i] == '\r') {
					i++
				}
				out.WriteString(query[spaceStart:i])
				nameStart := i
				for i < len(query) && isSQLIdentifierContinue(query[i]) {
					i++
				}
				name := query[nameStart:i]
				if tables[strings.ToLower(name)] {
					out.WriteString("dbo.")
				}
				out.WriteString(name)
			}
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func rewriteMSSQLQuery(query string) string {
	query = rewriteMSSQLUpsert(query)
	query = mssqlTextPrimaryKey.ReplaceAllString(query, "$1 NVARCHAR(200) PRIMARY KEY")
	query = mssqlTextForeignKey.ReplaceAllString(query, "$1 NVARCHAR(200) NOT NULL REFERENCES")
	query = mssqlIndexedText.ReplaceAllString(query, "$1 NVARCHAR(200)")
	var out strings.Builder
	out.Grow(len(query) + 24)
	upperQuery := strings.ToUpper(strings.TrimSpace(query))
	isCreateTable := strings.HasPrefix(upperQuery, "CREATE TABLE IF NOT EXISTS ")
	if isCreateTable {
		query = query[len("CREATE TABLE "):]
	}
	for i := 0; i < len(query); {
		if query[i] == '\'' || query[i] == '"' || query[i] == '`' || query[i] == '[' {
			open := query[i]
			close := open
			if open == '[' {
				close = ']'
			}
			out.WriteByte(query[i])
			i++
			for i < len(query) {
				out.WriteByte(query[i])
				if query[i] == close {
					i++
					break
				}
				i++
			}
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			start := i
			for i < len(query) && query[i] != '\n' {
				i++
			}
			out.WriteString(query[start:i])
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			start := i
			i += 2
			for i+1 < len(query) && (query[i] != '*' || query[i+1] != '/') {
				i++
			}
			if i+1 < len(query) {
				i += 2
			}
			out.WriteString(query[start:i])
			continue
		}
		if match := mssqlStrftimeCall.FindStringSubmatchIndex(query[i:]); match != nil {
			value := strings.Trim(query[i+match[2]:i+match[3]], "'")
			if strings.EqualFold(query[i+match[2]:i+match[3]], "'now'") {
				out.WriteString("DATEDIFF_BIG(SECOND, '1970-01-01', SYSUTCDATETIME())")
			} else if value == "" {
				out.WriteString("NULL")
			} else {
				out.WriteString("DATEDIFF_BIG(SECOND, '1970-01-01', TRY_CONVERT(datetime2, ")
				out.WriteString(value)
				out.WriteString("))")
			}
			i += match[1]
			continue
		}
		if match := mssqlAutoincrementColumn.FindStringIndex(query[i:]); match != nil {
			out.WriteString("BIGINT IDENTITY(1,1) PRIMARY KEY")
			i += match[1]
			continue
		}
		if isSQLIdentifierStart(query[i]) {
			start := i
			i++
			for i < len(query) && isSQLIdentifierContinue(query[i]) {
				i++
			}
			token := query[start:i]
			switch strings.ToUpper(token) {
			case "BLOB":
				out.WriteString("VARBINARY(MAX)")
			case "DATETIME":
				out.WriteString("DATETIME2")
			case "BOOLEAN":
				out.WriteString("BIT")
			case "TEXT":
				out.WriteString("NVARCHAR(MAX)")
			case "FALSE":
				out.WriteByte('0')
			case "TRUE":
				out.WriteByte('1')
			case "KEY":
				prior := strings.ToUpper(strings.TrimSpace(out.String()))
				if strings.HasSuffix(prior, "PRIMARY") || strings.HasSuffix(prior, "FOREIGN") {
					out.WriteString(token)
				} else {
					out.WriteString("[key]")
				}
			case "IF":
				if isCreateTable && strings.HasPrefix(strings.ToUpper(query[i:]), " NOT EXISTS ") {
					i += len(" NOT EXISTS ")
					nameStart := i
					for i < len(query) && (isSQLIdentifierContinue(query[i]) || query[i] == '.') {
						i++
					}
					name := strings.TrimPrefix(query[nameStart:i], "dbo.")
					out.WriteString("IF OBJECT_ID(N'dbo.")
					out.WriteString(serverObjectName(name, true))
					out.WriteString("', N'U') IS NULL CREATE TABLE dbo.")
					out.WriteString(serverObjectName(name, true))
				} else {
					out.WriteString(token)
				}
			default:
				out.WriteString(token)
			}
			continue
		}
		out.WriteByte(query[i])
		i++
	}
	return out.String()
}

func rewriteMSSQLUpsert(query string) string {
	match := mssqlValuesUpsert.FindStringSubmatch(query)
	if match == nil {
		return query
	}
	table := serverObjectName(strings.TrimSpace(match[1]), true)
	columns := strings.Split(match[2], ",")
	values := strings.Split(match[3], ",")
	keys := strings.Split(match[4], ",")
	if len(columns) != len(values) || len(keys) == 0 {
		return query
	}
	for index := range columns {
		columns[index] = strings.TrimSpace(columns[index])
		values[index] = strings.TrimSpace(values[index])
	}
	for index := range keys {
		keys[index] = strings.TrimSpace(keys[index])
	}
	var out strings.Builder
	out.WriteString("MERGE INTO dbo.")
	out.WriteString(table)
	out.WriteString(" WITH (HOLDLOCK) AS target USING (SELECT ")
	for index, column := range columns {
		if index > 0 {
			out.WriteString(", ")
		}
		out.WriteString(values[index])
		out.WriteString(" AS ")
		out.WriteString(column)
	}
	out.WriteString(") AS source ON ")
	for index, key := range keys {
		if index > 0 {
			out.WriteString(" AND ")
		}
		out.WriteString("target.")
		out.WriteString(key)
		out.WriteString(" = source.")
		out.WriteString(key)
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(match[5])), "UPDATE") {
		assignments := mssqlExcludedColumn.ReplaceAllString(match[6], "source.$1")
		out.WriteString(" WHEN MATCHED THEN UPDATE SET ")
		out.WriteString(assignments)
	}
	out.WriteString(" WHEN NOT MATCHED THEN INSERT (")
	out.WriteString(strings.Join(columns, ", "))
	out.WriteString(") VALUES (")
	for index, column := range columns {
		if index > 0 {
			out.WriteString(", ")
		}
		out.WriteString("source.")
		out.WriteString(column)
	}
	out.WriteString(");")
	return out.String()
}

func isSQLIdentifierStart(value byte) bool {
	return value == '_' || value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z'
}

func isSQLIdentifierContinue(value byte) bool {
	return isSQLIdentifierStart(value) || value >= '0' && value <= '9'
}

func (c *instrumentedConn) CheckNamedValue(value *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(value)
	}
	return driver.ErrSkip
}

type instrumentedStmt struct {
	driver.Stmt
	query       string
	prefix      bool
	cacheReader bool
	conn        *instrumentedConn
}

func (s *instrumentedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	stmt, ok := s.Stmt.(driver.StmtExecContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	result, err := stmt.ExecContext(ctx, args)
	observeQuery(s.query, len(args), start, err)
	if err == nil && s.conn != nil {
		s.conn.noteWrite(ctx, s.query)
	}
	return result, err
}

func (s *instrumentedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if s.cacheReader && localCache != nil && localCache.isExpired() {
		start := time.Now()
		rows, err := localCache.freshRemoteQuery(ctx, s.query, args)
		observeCache("refresh", s.query, false, start)
		if err != nil {
			observeDebugQuery(s.query, len(args), 0, start, err)
			return nil, err
		}
		return observeDebugRows(rows, s.query, len(args), start), nil
	}
	stmt, ok := s.Stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	rows, err := stmt.QueryContext(ctx, args)
	observeQueryMetrics(s.query, start, err)
	if err != nil {
		observeDebugQuery(s.query, len(args), 0, start, err)
	}
	if err != nil && s.prefix && localCache != nil {
		cacheStart := time.Now()
		if cached, cacheErr := localCache.fallbackQuery(ctx, s.query, args); cacheErr == nil {
			observeCache("fallback", s.query, true, cacheStart)
			return observeDebugRows(cached, s.query, len(args), start), nil
		} else {
			observeCache("fallback", s.query, false, cacheStart)
		}
	}
	if err == nil && s.cacheReader && localCache != nil {
		cacheStart := time.Now()
		rows = localCache.readThrough(rows, ctx, s.query, args)
		observeCache("read_through", s.query, false, cacheStart)
	}
	if err == nil {
		rows = observeDebugRows(rows, s.query, len(args), start)
	}
	return rows, err
}

func queryWrites(query string) bool {
	fields := strings.Fields(strings.TrimSpace(query))
	if len(fields) == 0 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "insert", "update", "delete", "replace", "create", "alter", "drop":
		return true
	default:
		return false
	}
}
