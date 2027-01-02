package db_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/db"
)

// An older binary left on PATH must say why it refuses a newer database.
func TestOpenReadOnly_NewerSchema(t *testing.T) {
	t.Setenv("DROIDS_MEM_DB", filepath.Join(t.TempDir(), "mem.db"))
	conn, err := db.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Init(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	ro, err := db.OpenReadOnly()
	if err == nil {
		ro.Close()
		t.Fatal("opened a database newer than the binary")
	}
	if !strings.Contains(err.Error(), "v999") || !strings.Contains(err.Error(), "update droids-mem") {
		t.Errorf("error hides the cause: %v", err)
	}
}
