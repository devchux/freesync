package cache

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Disk stores revisioned blocks and expiring metadata for one connection.
type Disk struct{ db *sql.DB }

func OpenDisk(path string) (*Disk, error) {
	if path == "" {
		return nil, os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	file.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		PRAGMA busy_timeout = 2000;
		PRAGMA auto_vacuum = INCREMENTAL;
		CREATE TABLE IF NOT EXISTS blocks (key TEXT PRIMARY KEY, data BLOB NOT NULL, used INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS blocks_used ON blocks(used);
		CREATE TABLE IF NOT EXISTS metadata (key TEXT PRIMARY KEY, data BLOB NOT NULL, checked INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS metadata_checked ON metadata(checked);
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Disk{db: db}, nil
}

func (d *Disk) Close() { d.db.Close() }

func (d *Disk) Block(ctx context.Context, key string) []byte {
	var data []byte
	_ = d.db.QueryRowContext(ctx, "UPDATE blocks SET used = ? WHERE key = ? RETURNING data", time.Now().UnixNano(), key).Scan(&data)
	return data
}

// PutBlock caps this connection's disk cache at 512 one-MiB blocks.
func (d *Disk) PutBlock(ctx context.Context, key string, data []byte) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO blocks VALUES (?, ?, ?)", key, data, time.Now().UnixNano()); err != nil {
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM blocks WHERE key IN (SELECT key FROM blocks ORDER BY used DESC LIMIT -1 OFFSET 512)"); err != nil {
		return
	}
	_ = tx.Commit()
}

func (d *Disk) Metadata(ctx context.Context, key string, ttl time.Duration, value any) bool {
	var data []byte
	now := time.Now()
	err := d.db.QueryRowContext(ctx, "SELECT data FROM metadata WHERE key = ? AND checked BETWEEN ? AND ?", key, now.Add(-ttl).UnixNano(), now.UnixNano()).Scan(&data)
	return err == nil && json.Unmarshal(data, value) == nil
}

func (d *Disk) PutMetadata(ctx context.Context, key string, checked time.Time, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	// Bound both the number and size of persisted metadata records.
	if len(data) > 64<<10 {
		return
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO metadata VALUES (?, ?, ?)", key, data, checked.UnixNano()); err != nil {
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM metadata WHERE key IN (SELECT key FROM metadata ORDER BY checked DESC LIMIT -1 OFFSET 4096)"); err != nil {
		return
	}
	_ = tx.Commit()
}

func (d *Disk) DeleteMetadata(key string) {
	_, _ = d.db.Exec("DELETE FROM metadata WHERE key = ?", key)
}

func (d *Disk) Clear() {
	_, _ = d.db.Exec("DELETE FROM metadata; DELETE FROM blocks; PRAGMA incremental_vacuum")
}
