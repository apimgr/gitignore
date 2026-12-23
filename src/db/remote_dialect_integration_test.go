package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoteDialectIntegration(t *testing.T) {
	driverName := os.Getenv("APIMGR_TEST_REMOTE_DRIVER")
	if driverName == "" {
		t.Skip("APIMGR_TEST_REMOTE_DRIVER is not set")
	}
	url := os.Getenv("APIMGR_TEST_REMOTE_URL")
	if url == "" {
		t.Fatal("APIMGR_TEST_REMOTE_URL is required when a remote driver is selected")
	}
	dataDir := t.TempDir()
	config := ConnectionConfig{Driver: driverName, URL: url}
	if err := Init(dataDir, config); err != nil {
		t.Fatalf("initialize %s schema: %v", driverName, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if !DatabaseHadDataAtInit() {
		sourcePath := filepath.Join(dataDir, "restore-source.db")
		if err := makeSQLiteSeedFixture(sourcePath); err != nil {
			t.Fatal(err)
		}
		if err := SeedSQLiteDatabase(ctx, sourcePath); err != nil {
			t.Fatalf("seed empty %s database: %v", driverName, err)
		}
		var value int64
		if err := conn.QueryRowContext(ctx, rewriteDialectQuery("SELECT value FROM server_stats WHERE name = ?", driverName), "seed_probe").Scan(&value); err != nil {
			t.Fatalf("read seeded %s row: %v", driverName, err)
		}
		if value != 19 {
			t.Fatalf("seeded %s row value = %d, want 19", driverName, value)
		}
	}
	if err := Close(); err != nil {
		t.Fatalf("close %s database after first initialization: %v", driverName, err)
	}
	if err := Init(dataDir, config); err != nil {
		t.Fatalf("initialize %s schema twice: %v", driverName, err)
	}
	defer func() { _ = Close() }()
	if err := Write(ctx, func(tx Transaction) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO server_stats(name, value) VALUES(?, ?) ON CONFLICT(name) DO UPDATE SET value = excluded.value`, "dialect_probe", 7); err != nil {
			return err
		}
		var value int64
		if err := tx.QueryRowContext(ctx, "SELECT value FROM server_stats WHERE name = ?", "dialect_probe").Scan(&value); err != nil {
			return err
		}
		if value != 7 {
			t.Fatalf("upsert returned %d, want 7", value)
		}
		return nil
	}); err != nil {
		t.Fatalf("%s query and upsert: %v", driverName, err)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "db", "server.db")); !os.IsNotExist(err) {
		t.Fatalf("remote %s driver created a local SQLite database: %v", driverName, err)
	}
}

func makeSQLiteSeedFixture(path string) error {
	database, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	tables := []string{
		"rate_limits", "rate_limit_events", "audit_log", "scheduler_tasks", "scheduler_history", "backups",
		"ip_blocks", "server_stat_hours", "pgp_key_metadata", "security_reports", "security_thanks", "owners", "api_tokens",
	}
	for _, table := range tables {
		if _, err := database.Exec("CREATE TABLE " + table + " (fixture TEXT)"); err != nil {
			return err
		}
	}
	if _, err := database.Exec("CREATE TABLE server_stats (name TEXT PRIMARY KEY, value INTEGER NOT NULL)"); err != nil {
		return err
	}
	_, err = database.Exec("INSERT INTO server_stats(name, value) VALUES(?, ?)", "seed_probe", 19)
	return err
}
