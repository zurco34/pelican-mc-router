// sqlite-recovery provides offline SQLite integrity and snapshot operations.
package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func main() {
	operation := flag.String("operation", "integrity", "integrity, backup, restore, or compact")
	source := flag.String("source", "", "source SQLite database path")
	target := flag.String("target", "", "new target SQLite database path")
	flag.Parse()
	var err error
	switch *operation {
	case "integrity":
		err = integrity(*source)
	case "backup", "restore":
		err = copyDatabase(*source, *target)
	case "compact":
		err = compact(*source)
	default:
		err = errors.New("unknown operation")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%s completed successfully\n", *operation)
}

// Open an existing regular database, never creating one as a side effect of a
// misspelled source. URI-escape paths, so '?' and '#' remain literal filenames.
func openDatabase(path string, writable bool) (*sql.DB, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("source must be an existing nonempty regular database")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("resolve database path")
	}
	mode := "ro"
	if writable {
		mode = "rw"
	}
	uri := url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, errors.New("open database")
	}
	db.SetMaxOpenConns(1)
	if err := checkIntegrity(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func checkIntegrity(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA integrity_check`)
	if err != nil {
		return errors.New("integrity check failed")
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var result string
		if rows.Scan(&result) != nil || result != "ok" {
			return errors.New("integrity check failed")
		}
		count++
	}
	if rows.Err() != nil || count != 1 {
		return errors.New("integrity check failed")
	}
	return nil
}

func integrity(path string) error {
	db, err := openDatabase(path, false)
	if err != nil {
		return err
	}
	return db.Close()
}

// SQLite snapshots include committed WAL frames. Raw file copies can silently
// discard them. The service must still be stopped for operational consistency
// with routing state and mounted secrets. Existing targets are never replaced.
func copyDatabase(source, target string) (err error) {
	if target == "" {
		return errors.New("distinct target path is required")
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return errors.New("resolve target path")
	}
	target = absolute
	db, err := openDatabase(source, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return errors.New("create target directory")
	}
	out, err := os.OpenFile(target, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("create new target database")
	}
	defer func() {
		out.Close()
		if err != nil {
			_ = os.Remove(target)
		}
	}()
	// The exclusive, empty file reserves the path. SQLite accepts an empty target
	// for VACUUM INTO. Protect its directory from other writers, as with the DB.
	if _, err := db.Exec(`VACUUM INTO ?`, target); err != nil {
		return errors.New("snapshot database")
	}
	if err := out.Sync(); err != nil {
		return errors.New("sync target database")
	}
	if err := integrity(target); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(target))
	if err != nil {
		return errors.New("open target directory for sync")
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil {
		return errors.New("sync target directory")
	}
	return nil
}

func compact(path string) error {
	db, err := openDatabase(path, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM`); err != nil {
		return errors.New("compact database")
	}
	return checkIntegrity(db)
}
