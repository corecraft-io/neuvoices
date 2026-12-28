// Package stats 提供站点访问统计（持久化到与登录共用的 SQLite 数据库）。
package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Store 管理 site_stats 表。
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS site_stats (
  key        TEXT PRIMARY KEY,
  value      INTEGER NOT NULL,
  updated_at DATETIME NOT NULL
);
`

// OpenStore 打开（必要时创建）SQLite 数据库并确保统计表存在。
func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("sqlite pragma: %w", err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite migrate stats: %w", err)
	}
	return &Store{db: db}, nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error { return s.db.Close() }

// PageViews 返回累计页面访问次数；初始为 0。
func (s *Store) PageViews(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT value FROM site_stats WHERE key = 'page_views'`).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("stats: read page views: %w", err)
	}
	return n, nil
}

// IncrementPageViews 原子递增页面访问次数并返回最新值。
func (s *Store) IncrementPageViews(ctx context.Context) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var n int64
	err := s.db.QueryRowContext(ctx, `
INSERT INTO site_stats (key, value, updated_at) VALUES ('page_views', 1, ?)
ON CONFLICT(key) DO UPDATE SET value = value + 1, updated_at = excluded.updated_at
RETURNING value`, now).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("stats: increment page views: %w", err)
	}
	return n, nil
}
