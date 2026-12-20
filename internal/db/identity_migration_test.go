package db_test

import (
	"database/sql"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/db"
)

func seedStale(t *testing.T) *sql.DB {
	t.Helper()
	conn := loadFixture(t, "schema_v11.sql")
	for _, m := range []struct{ id, learned, fp string }{
		{"mem_a", "Use tabs not spaces", "old_a"},
		{"mem_b", "use tabs, not spaces.", "old_b"}, // same claim as mem_a
		{"mem_c", "Use spaces not tabs", "old_c"},
	} {
		if _, err := conn.Exec(`
			INSERT INTO memories (id, session_id, task_type, kind, title, what, learned, fingerprint, created_at, updated_at)
			VALUES (?, 'sess', 'app', 'user_rule', 'Indentation', 'w', ?, ?, 1, 1)`,
			m.id, m.learned, m.fp); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func fingerprints(t *testing.T, conn *sql.DB) (got [3]string) {
	t.Helper()
	for i, id := range []string{"mem_a", "mem_b", "mem_c"} {
		if err := conn.QueryRow(`SELECT fingerprint FROM memories WHERE id = ?`, id).Scan(&got[i]); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

func TestMigrate_RekeysFingerprintsAndKeepsCollidingRows(t *testing.T) {
	conn := seedStale(t)
	if err := db.Migrate(conn); err != nil {
		t.Fatal(err)
	}
	got := fingerprints(t, conn)
	want := [3]string{
		db.Fingerprint("app", "user_rule", "Indentation", "Use tabs not spaces"),
		"old_b",
		db.Fingerprint("app", "user_rule", "Indentation", "Use spaces not tabs"),
	}
	if got != want {
		t.Errorf("fingerprints = %v, want %v", got, want)
	}
}

func TestMigrate_RekeyRollsBackAsOne(t *testing.T) {
	conn := seedStale(t)
	if _, err := conn.Exec(`CREATE TRIGGER fail BEFORE UPDATE OF fingerprint ON memories
		WHEN OLD.id = 'mem_c' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(conn); err == nil {
		t.Fatal("Migrate succeeded despite failing update")
	}
	if got := fingerprints(t, conn); got != [3]string{"old_a", "old_b", "old_c"} {
		t.Errorf("partial rekey: %v", got)
	}
	if v := userVersion(t, conn); v != 11 {
		t.Errorf("user_version = %d, want 11", v)
	}
}
