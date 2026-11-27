package demo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"modernc.org/sqlite"
)

const (
	iterations = 120000
	itemSQL    = `SELECT name, abs(score) FROM items WHERE id = ?`
	slowSQL    = `WITH RECURSIVE numbers(n) AS (
    SELECT 1 UNION ALL SELECT n + 1 FROM numbers WHERE n < ?
) SELECT sum(n) FROM numbers`
)

// Store owns one connection to the in-memory SQLite database.
type Store struct {
	db *sql.DB
}

type item struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Score int64  `json:"score"`
}

type aggregate struct {
	Iterations int   `json:"iterations"`
	Total      int64 `json:"total"`
}

// Open initializes the database with fixed demo data.
func Open(ctx context.Context) (*Store, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("configure demo database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := initialize(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize demo database: %w", err)
	}
	return &Store{db: db}, nil
}

func initialize(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `CREATE TABLE items (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    score INTEGER NOT NULL
)`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO items (id, name, score) VALUES (?, ?, ?), (?, ?, ?)`,
		"demo", "Synthetic item", int64(7), "overflow", "Synthetic overflow fixture", int64(math.MinInt64))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Close disposes of the in-memory database.
func (s *Store) Close() error { return s.db.Close() }

// Version reads the engine version from the active SQLite connection.
func (s *Store) Version(ctx context.Context) (string, error) {
	var version string
	err := s.db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version)
	return version, err
}

func (s *Store) lookup(ctx context.Context, id string) (item, error) {
	value := item{ID: id}
	err := s.db.QueryRowContext(ctx, itemSQL, id).Scan(&value.Name, &value.Score)
	return value, err
}

func (s *Store) sum(ctx context.Context) (aggregate, error) {
	value := aggregate{Iterations: iterations}
	err := s.db.QueryRowContext(ctx, slowSQL, iterations).Scan(&value.Total)
	return value, err
}

type failure string

const (
	databaseFailure failure = "database_error"
	integerOverflow failure = "sqlite_integer_overflow"
	queryDeadline   failure = "deadline_exceeded"
	queryCanceled   failure = "canceled"
)

func classifyFailure(err, contextErr error) failure {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(contextErr, context.DeadlineExceeded):
		return queryDeadline
	case errors.Is(err, context.Canceled) || errors.Is(contextErr, context.Canceled):
		return queryCanceled
	}
	var sqliteError *sqlite.Error
	if errors.As(err, &sqliteError) && sqliteError.Code() == 1 &&
		strings.Contains(sqliteError.Error(), "integer overflow") {
		return integerOverflow
	}
	return databaseFailure
}
