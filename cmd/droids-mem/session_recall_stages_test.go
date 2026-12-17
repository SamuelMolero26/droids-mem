package main

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
)

// Records, per case, whether the default scoped mem_search returns the target
// and whether hook injection surfaces it. A false is a measured lexical miss,
// not an assertion that the behavior is desired.
func TestRecallStages(t *testing.T) {
	t.Setenv("DROIDS_MEM_HOME", t.TempDir())
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetMaxOpenConns(1)
	if err := db.Init(conn); err != nil {
		t.Fatal(err)
	}
	s := store.New(conn)

	// 60 same-project rows so term frequencies can fall under the rarity rates.
	for i := range 60 {
		title := fmt.Sprintf("Maintenance note %d", i)
		if _, err := conn.Exec(`INSERT INTO memories(id, session_id, task_type, kind, title, what, learned, tags, fingerprint, created_at, updated_at)
			VALUES (?, 's', 'project', 'task_pattern', ?, 'Routine upkeep', 'Follow the checklist', '', ?, 1, 1)`, title, title, title); err != nil {
			t.Fatal(err)
		}
	}
	add := func(title, what, learned, tags string) string {
		t.Helper()
		r, err := s.Save(t.Context(), store.SaveRequest{TaskType: "project", Kind: "task_pattern", Title: title, What: what, Learned: learned, Tags: tags})
		if err != nil || r.Status != "saved" {
			t.Fatalf("seed %q: %v %v", title, r, err)
		}
		return r.ID
	}

	cases := []struct {
		name, query          string
		id                   string
		wantSearch, wantHook bool
	}{
		{"what-only", "zephyrgate", add("Nightly job notes", "Debug the zephyrgate scheduler", "Restart it after deploys", ""), true, false},
		{"tag-only", "quokkaflow", add("Queue tuning notes", "Adjust worker counts", "Raise concurrency slowly", "quokkaflow"), true, false},
		{"identifier", "ParseWidgetConfig", add("ParseWidgetConfig rejects empty input", "Config loader", "Validate before parsing", ""), true, true},
		{"stemmed", "rotated credential", add("Rotating credentials safely", "Secrets hygiene", "Revoke the old key last", ""), true, true},
		{"typo", "kuberntes", add("Kubernetes pod eviction", "Cluster ops", "Set disruption budgets", ""), false, false},
		{"multilingual", "revertir migración datos", add("Database migration rollback checklist", "Schema changes", "Rehearse the rollback", ""), false, false},
	}
	for _, c := range cases {
		resp, err := s.Search(t.Context(), store.SearchRequest{Query: c.query, TaskType: "project"})
		if err != nil {
			t.Fatal(err)
		}
		var search, hook bool
		for _, r := range resp.Results {
			search = search || r.ID == c.id
		}
		for _, r := range hookRecall(t.Context(), s, "stages-"+c.name, "project", c.query) {
			hook = hook || r.ID == c.id
		}
		t.Logf("%-12s search=%-5v hook=%-5v", c.name, search, hook)
		if search != c.wantSearch || hook != c.wantHook {
			t.Errorf("%s: search=%v hook=%v, want search=%v hook=%v", c.name, search, hook, c.wantSearch, c.wantHook)
		}
	}
}
