package db

import (
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type DB struct {
	*sql.DB
	rdb *sql.DB    // read-only pool — higher concurrency, no write mutex
	wmu sync.Mutex // serializes writes to avoid SQLITE_BUSY
}

const (
	sqliteMaxOpenConns = 1
	sqliteBusyTimeout  = 5000
)

func Open(path string) (*DB, error) {
	inMemory := path == ":memory:" || strings.Contains(path, "mode=memory")

	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	params := fmt.Sprintf("_busy_timeout=%d&_foreign_keys=on&_loc=UTC", sqliteBusyTimeout)
	if !inMemory {
		params = "_journal_mode=WAL&" + params
	}
	dsn := path + sep + params

	// Write connection pool: low concurrency, serialized by wmu
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	sqlDB.SetMaxOpenConns(sqliteMaxOpenConns)
	sqlDB.SetMaxIdleConns(sqliteMaxOpenConns)

	if !inMemory {
		if err := applySQLitePragmas(sqlDB); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("configure sqlite pragmas: %w", err)
		}
	}

	// Read connection pool: high concurrency, WAL allows parallel reads
	rDB, err := sql.Open("sqlite", dsn+"&_query_only=true")
	if err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	rDB.SetMaxOpenConns(16)
	rDB.SetMaxIdleConns(8)

	d := &DB{DB: sqlDB, rdb: rDB}
	if err := d.RunMigrations(); err != nil {
		sqlDB.Close()
		rDB.Close()
		return nil, fmt.Errorf("run migrations: %w", err)
	}
	return d, nil
}

// OpenReadOnly opens an existing project for inspection without applying migrations.
func OpenReadOnly(filename string) (*DB, error) {
	dsn := filename
	if !strings.HasPrefix(dsn, "file:") {
		// Report a missing file by name rather than SQLite's generic open error.
		if _, err := os.Stat(filename); err != nil {
			return nil, err
		}
		dsn = "file:" + (&url.URL{Path: filepath.ToSlash(filename)}).EscapedPath()
	}
	file, rawQuery, _ := strings.Cut(dsn, "?")
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, err
	}
	// Enforce read-only mode in SQLite itself, even if the file disappears
	// between the existence check and opening the connection.
	params.Set("mode", "ro")
	conn, err := sql.Open("sqlite", file+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, err
	}
	return &DB{DB: conn}, nil
}

func (d *DB) Close() error {
	if d.rdb != nil {
		d.rdb.Close()
	}
	return d.DB.Close()
}

func (d *DB) RunMigrations() error {
	// Ensure schema_migrations table exists
	_, err := d.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		version, err := parseVersion(entry.Name())
		if err != nil {
			return fmt.Errorf("parse migration version %s: %w", entry.Name(), err)
		}

		var count int
		if err := d.QueryRow("SELECT COUNT(*) FROM schema_migrations WHERE version = ?", version).Scan(&count); err != nil {
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if count > 0 {
			continue
		}

		content, err := migrationsFS.ReadFile(path.Join("migrations", entry.Name()))
		if err != nil {
			return fmt.Errorf("read migration %s: %w", entry.Name(), err)
		}

		tx, err := d.Begin()
		if err != nil {
			return fmt.Errorf("begin tx for migration %d: %w", version, err)
		}

		if _, err := tx.Exec(string(content)); err != nil {
			tx.Rollback()
			return fmt.Errorf("exec migration %d: %w", version, err)
		}

		if _, err := tx.Exec("INSERT INTO schema_migrations (version) VALUES (?)", version); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", version, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", version, err)
		}
	}

	return nil
}

func parseVersion(filename string) (int, error) {
	parts := strings.SplitN(filename, "_", 2)
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid migration filename: %s", filename)
	}
	return strconv.Atoi(parts[0])
}

func applySQLitePragmas(db *sql.DB) error {
	if _, err := db.Exec(fmt.Sprintf("PRAGMA busy_timeout=%d", sqliteBusyTimeout)); err != nil {
		return fmt.Errorf("set busy_timeout: %w", err)
	}

	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return fmt.Errorf("set journal_mode: %w", err)
	}
	if strings.ToLower(mode) != "wal" {
		return fmt.Errorf("journal_mode=%s, want WAL", mode)
	}

	return nil
}

// --- Webhook Events ---

// WebhookEventExists checks if a webhook event with the given delivery_id has already been processed
func (d *DB) WebhookEventExists(deliveryID string) (bool, error) {
	if deliveryID == "" {
		return false, nil // No delivery ID means we can't check for duplicates
	}
	var count int
	if err := d.QueryRow("SELECT COUNT(*) FROM webhook_events WHERE delivery_id = ?", deliveryID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// CreateWebhookEvent inserts a new webhook event record
func (d *DB) CreateWebhookEvent(id, source, eventType, deliveryID, payload string) error {
	_, err := d.Exec(
		"INSERT INTO webhook_events (id, source, event_type, delivery_id, payload, status) VALUES (?, ?, ?, ?, ?, 'received')",
		id, source, eventType, deliveryID, payload,
	)
	return err
}

// UpdateWebhookEventStatus updates the status and error message of a webhook event
func (d *DB) UpdateWebhookEventStatus(id, status, errorMsg string) error {
	_, err := d.Exec(
		"UPDATE webhook_events SET status = ?, error_message = ?, processed_at = datetime('now') WHERE id = ?",
		status, errorMsg, id,
	)
	return err
}
