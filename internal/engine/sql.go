package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	duckdb "github.com/duckdb/duckdb-go/v2"
	sqlite "github.com/mattn/go-sqlite3"
)

type sqlStore struct {
	db      *sql.DB
	writers sync.Mutex
}

func openSQLite(dir string) (Store, string, error) {
	dsn := url.URL{Scheme: "file", Path: filepath.Join(dir, "data.sqlite"), RawQuery: "_journal_mode=WAL&_synchronous=FULL&_busy_timeout=10000"}
	return openSQL("sqlite3", dsn.String(), "SELECT sqlite_version()")
}

func openDuck(dir string) (Store, string, error) {
	return openSQL("duckdb", filepath.Join(dir, "data.duckdb")+"?threads=4", "SELECT version()")
}

func openSQL(driver, dsn, versionQuery string) (Store, string, error) {
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, "", err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS records (k BIGINT PRIMARY KEY, v BLOB NOT NULL)")
	if err != nil {
		return nil, "", errors.Join(err, db.Close())
	}
	var version string
	if err := db.QueryRow(versionQuery).Scan(&version); err != nil {
		return nil, "", errors.Join(err, db.Close())
	}
	return &sqlStore{db: db}, version, nil
}

func (s *sqlStore) Get(ctx context.Context, key uint64) ([]byte, error) {
	var value []byte
	err := s.db.QueryRowContext(ctx, "SELECT v FROM records WHERE k = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMissing
	}
	return value, err
}

func (s *sqlStore) Insert(ctx context.Context, rows []Record) error {
	if len(rows) == 0 {
		return nil
	}
	args := make([]any, 0, 2*len(rows))
	for _, row := range rows {
		args = append(args, row.Key, row.Value)
	}
	query := "INSERT INTO records VALUES " + strings.Repeat("(?,?),", len(rows)-1) + "(?,?)"
	s.writers.Lock()
	defer s.writers.Unlock()
	_, err := s.db.ExecContext(ctx, query, args...)
	var sqErr sqlite.Error
	if errors.As(err, &sqErr) && (sqErr.ExtendedCode == sqlite.ErrConstraintPrimaryKey || sqErr.ExtendedCode == sqlite.ErrConstraintUnique) {
		return ErrExists
	}
	var duckErr *duckdb.Error
	if errors.As(err, &duckErr) && duckErr.Type == duckdb.ErrorTypeConstraint {
		return ErrExists
	}
	return err
}

func (s *sqlStore) change(ctx context.Context, statement string, args ...any) error {
	s.writers.Lock()
	defer s.writers.Unlock()
	result, err := s.db.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrMissing
	}
	if rows != 1 {
		return fmt.Errorf("mutation affected %d rows", rows)
	}
	return nil
}

func (s *sqlStore) Update(ctx context.Context, row Record) error {
	return s.change(ctx, "UPDATE records SET v = ? WHERE k = ?", row.Value, row.Key)
}

func (s *sqlStore) Delete(ctx context.Context, key uint64) error {
	return s.change(ctx, "DELETE FROM records WHERE k = ?", key)
}

func (s *sqlStore) Scan(ctx context.Context, from uint64, limit int) ([]Record, error) {
	if limit <= 0 {
		return []Record{}, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT k, v FROM records WHERE k >= ? ORDER BY k LIMIT ?", from, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]Record, 0, limit)
	for rows.Next() {
		var row Record
		if err := rows.Scan(&row.Key, &row.Value); err != nil {
			return nil, err
		}
		records = append(records, row)
	}
	return records, rows.Err()
}

func (s *sqlStore) Close() error { return s.db.Close() }
