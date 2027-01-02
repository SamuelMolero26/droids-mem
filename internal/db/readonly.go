package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
)

// OpenReadOnly never initializes, migrates, changes permissions or rescrubs.
// Use normal SQLite locking: an immutable connection would miss live WAL writes.
func OpenReadOnly() (*sql.DB, error) {
	path, err := filepath.Abs(ResolvePath())
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	conn, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	if err := AssertBootReady(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	version, err := readUserVersion(conn)
	if err == nil && version != CurrentSchemaVersion {
		err = fmt.Errorf("database is at schema v%d but this binary supports v%d: update droids-mem", version, CurrentSchemaVersion)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
