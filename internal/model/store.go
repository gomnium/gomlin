package model

import (
	"context"
	"database/sql"
	_ "github.com/mattn/go-sqlite3"
	"net/url"
	"os"
	"path/filepath"
)

type Store struct {
	*Client
	pool *sql.DB
}

func Open(ctx context.Context, directory string) (*Store, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	file := filepath.Join(directory, "runs.db")
	f, e := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = f.Close(); e != nil {
		return nil, e
	}
	absolute, e := filepath.Abs(file)
	if e != nil {
		return nil, e
	}
	uriPath := filepath.ToSlash(absolute)
	if volume := filepath.VolumeName(absolute); len(volume) == 2 && volume[1] == ':' {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath, RawQuery: "_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL"}
	db, e := sql.Open("sqlite3", u.String())
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	client, e := NewClient(db, "sqlite3")
	if e == nil {
		e = client.Schema.Create(ctx)
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	return &Store{client, db}, nil
}
func (s *Store) Close() error { return s.pool.Close() }
