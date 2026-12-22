package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldDatabase creates a database file as released before rollback support, with a secret
// written the way versions before masking did.
func oldDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "akson.db")
	raw := openRaw(t, path)
	defer raw.Close()
	if _, err := raw.Exec(oldSchema + `UPDATE services SET env = '{"DB_PASSWORD":"hunter2"}';`); err != nil {
		t.Fatal(err)
	}
	return path
}

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	return raw
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	found, err := filepath.Glob(path + ".yedek-*")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func assertNotMigrated(t *testing.T, db *DB) {
	t.Helper()
	for _, c := range addedColumns {
		exists, err := db.hasColumn(c.table, c.column)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("%s.%s was added although the migration failed", c.table, c.column)
		}
	}
}

func TestNew_BacksUpBeforeMigrating(t *testing.T) {
	path := oldDatabase(t)
	database, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	database.Close()

	found := backups(t, path)
	if len(found) != 1 {
		t.Fatalf("want one backup, got %v", found)
	}
	info, err := os.Stat(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("backup mode = %v, want 0600", info.Mode().Perm())
	}
	content, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "hunter2") {
		t.Error("backup contains a secret")
	}

	raw := openRaw(t, found[0])
	defer raw.Close()
	assertNotMigrated(t, &DB{conn: raw}) // the backup has the old structure
	var status, env string
	if err := raw.QueryRow(`SELECT d.status, s.env FROM deployments d JOIN services s ON s.id = d.service_id WHERE d.id = 'dep-old'`).Scan(&status, &env); err != nil {
		t.Fatalf("old row missing from backup: %v", err)
	}
	if status != "success" || !strings.Contains(env, "DB_PASSWORD") {
		t.Errorf("unexpected backup row: %q %q", status, env)
	}
}

func TestNew_NoBackupWhenNothingToMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "akson.db")
	for range 2 { // a new database, then an up-to-date one
		database, err := New(path)
		if err != nil {
			t.Fatal(err)
		}
		database.Close()
	}
	if found := backups(t, path); len(found) != 0 {
		t.Errorf("unexpected backups: %v", found)
	}
}

func TestMigrate_StopsWhenBackupFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	path := oldDatabase(t)
	raw := openRaw(t, path)
	defer raw.Close()
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700) //nolint:errcheck

	database := &DB{conn: raw}
	err := database.migrate(addedColumns)
	if err == nil || !strings.Contains(err.Error(), "back up database") {
		t.Fatalf("want a backup error, got %v", err)
	}
	assertNotMigrated(t, database)
}

func TestMigrate_AddsAllColumnsOrNone(t *testing.T) {
	path := oldDatabase(t)
	raw := openRaw(t, path)
	defer raw.Close()

	database := &DB{conn: raw}
	// SQLite refuses a NOT NULL column without a default, after the valid ones were added.
	broken := append(append([]addedColumn{}, addedColumns...), addedColumn{"deployments", "broken", "TEXT NOT NULL"})
	if err := database.migrate(broken); err == nil {
		t.Fatal("want an error for the broken column")
	}
	assertNotMigrated(t, database)
	if found := backups(t, path); len(found) != 0 {
		t.Errorf("a failed migration should not leave its backup behind: %v", found)
	}
}
