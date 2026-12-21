package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	_ "modernc.org/sqlite"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- merged from race_doctor_test.go ---

// fileBackedStore opens a real file-backed SQLite DB so concurrent writes
// actually contend (in-memory ":memory:" DBs share no concurrency reality).
func fileBackedStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mem.db")
	conn, err := sql.Open("sqlite", db.BuildDSN(dbPath))
	if err != nil {
		t.Fatalf("open file db: %v", err)
	}
	conn.SetMaxOpenConns(8)
	if err := db.Init(conn); err != nil {
		t.Fatalf("init schema: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return store.New(conn), dbPath
}

// TestSave_ConcurrentDedupe verifies the BEGIN IMMEDIATE wrap + UPSERT path
// collapses concurrent identical saves to exactly one stored row with no
// UNIQUE constraint error surfaced to the caller.
func TestSave_ConcurrentDedupe(t *testing.T) {
	s, _ := fileBackedStore(t)

	const goroutines = 10
	req := store.SaveRequest{
		TaskType: "crm_upload",
		Kind:     "error_resolution",
		Title:    "HubSpot phone field mapping",
		What:     "Upload failed because target field was phone_number",
		Learned:  "Map Phone Number to phone",
		Tags:     "hubspot phone",
	}

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	saved := 0
	skipped := 0
	var mu sync.Mutex

	for range goroutines {
		wg.Go(func() {
			resp, err := s.Save(context.Background(), req)
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			defer mu.Unlock()
			switch resp.Status {
			case "saved":
				saved++
			case "skipped":
				skipped++
			}
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("concurrent save returned error: %v", err)
	}

	if saved != 1 {
		t.Errorf("expected exactly 1 saved, got %d", saved)
	}
	if skipped != goroutines-1 {
		t.Errorf("expected %d skipped, got %d", goroutines-1, skipped)
	}
}

// TestSearch_TotalReflectsFullMatchCount verifies the count(*) pre-limit
// query returns true match count, not just the returned page size.
func TestSearch_TotalReflectsFullMatchCount(t *testing.T) {
	s := newTestStore(t)
	// Save 7 distinct memories all mentioning "phone" but with enough divergent
	// content that Layer-2 Jaccard does not collapse them as near-duplicates.
	contexts := []struct{ title, what, learned string }{
		{"HubSpot phone mapping bug", "API rejected E164 number on contact create", "Strip leading + before sending"},
		{"Salesforce phone parsing", "CSV import dropped trailing extensions", "Quote phone column in CSV export"},
		{"Twilio phone webhook signature", "Verification failed under proxy", "Use raw body, not parsed JSON"},
		{"phone field NULL in Pipedrive", "Bulk update wiped phones", "Set ignore_empty=true on patch"},
		{"phone normalization for Zendesk", "Duplicate contacts created", "Strip whitespace before lookup"},
		{"international phone code prefix", "Belgian numbers truncated", "Preserve leading 0 in storage"},
		{"phone vs mobile column", "Excel imports conflated columns", "Map by header name not index"},
	}
	for _, c := range contexts {
		s.Save(context.Background(), store.SaveRequest{
			TaskType: "crm_upload",
			Kind:     "error_resolution",
			Title:    c.title,
			What:     c.what,
			Learned:  c.learned,
		})
	}

	resp, err := s.Search(context.Background(), store.SearchRequest{Query: "phone", Limit: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(resp.Results) != 3 {
		t.Errorf("expected 3 results in page, got %d", len(resp.Results))
	}
	if resp.Total != 7 {
		t.Errorf("expected Total=7 (full match count), got %d", resp.Total)
	}
}

// TestSearch_Unicode61KeepsIdentifierAtomic confirms the v1.0 tokenizer
// (`unicode61 tokenchars=_-`) treats snake_case / kebab-case identifiers as
// single tokens — the property we traded substring matching for. Decision
// #17 in the v1.0 plan re-baselined this test off the previous trigram
// behavior.
func TestSearch_Unicode61KeepsIdentifierAtomic(t *testing.T) {
	s := newTestStore(t)
	s.Save(context.Background(), store.SaveRequest{
		TaskType: "crm_upload",
		Kind:     "error_resolution",
		Title:    "field-mapping bug",
		What:     "phone_number column rejected the value",
		Learned:  "Strip leading plus before send",
		Tags:     "hubspot field-mapping",
	})

	respFull, err := s.Search(context.Background(), store.SearchRequest{Query: "phone_number"})
	if err != nil {
		t.Fatalf("Search full identifier: %v", err)
	}
	if respFull.Total == 0 {
		t.Error("unicode61 tokenizer should index 'phone_number' as one token")
	}

	respHyphen, err := s.Search(context.Background(), store.SearchRequest{Query: "field-mapping"})
	if err != nil {
		t.Fatalf("Search kebab identifier: %v", err)
	}
	if respHyphen.Total == 0 {
		t.Error("unicode61 tokenchars=_- should keep 'field-mapping' atomic")
	}
}

// --- merged from inspect_test.go ---

// TestGetRow_ProjectsAuthoredAt pins the D8 read surface: GetRow (the choke
// point behind mem_get, the CLI, and the TUI detail pane) must project
// authored_at as its own field, distinct from created_at.
func TestGetRow_ProjectsAuthoredAt(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	resp, err := s.Save(context.Background(), validReq())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	past := time.Now().Add(-72 * time.Hour).Unix()
	if _, err := conn.Exec(`UPDATE memories SET authored_at = ? WHERE id = ?`, past, resp.ID); err != nil {
		t.Fatalf("seed authored_at: %v", err)
	}

	m, err := s.GetRow(context.Background(), resp.ID)
	if err != nil {
		t.Fatalf("GetRow: %v", err)
	}
	if m.AuthoredAt != past {
		t.Errorf("AuthoredAt = %d, want %d", m.AuthoredAt, past)
	}
	if m.AuthoredAt == m.CreatedAt {
		t.Fatal("fixture bug: AuthoredAt should differ from CreatedAt")
	}
}

// Save stores task_type trimmed and lowercased, so the list filter must accept
// the caller's own spelling. A separator variant stays a different project.
func TestList_FilterByTaskType_NormalizesSpelling(t *testing.T) {
	s := newTestStore(t)
	saved, err := s.Save(t.Context(), ttReq("  AuditRepo  ", "Alpha lesson about caching", "cache the fetcher"))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := s.Save(t.Context(), ttReq("audit-repo", "Bravo lesson on retries", "backoff exponentially")); err != nil {
		t.Fatalf("save other project: %v", err)
	}
	for _, tt := range []string{"auditrepo", "AuditRepo", "  auditrepo  "} {
		resp, err := s.List(t.Context(), store.ListRequest{TaskType: tt})
		if err != nil {
			t.Fatalf("List(%q): %v", tt, err)
		}
		if resp.Total != 1 || len(resp.Memories) != 1 || resp.Memories[0].ID != saved.ID {
			t.Errorf("List(%q) = %d rows (total %d), want only %s", tt, len(resp.Memories), resp.Total, saved.ID)
		}
	}
}

func TestList_ProjectsAuthoredAt(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	resp, err := s.Save(context.Background(), validReq())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	past := time.Now().Add(-72 * time.Hour).Unix()
	if _, err := conn.Exec(`UPDATE memories SET authored_at = ? WHERE id = ?`, past, resp.ID); err != nil {
		t.Fatalf("seed authored_at: %v", err)
	}

	listResp, err := s.List(context.Background(), store.ListRequest{TaskType: "crm_upload"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listResp.Memories) != 1 {
		t.Fatalf("expected 1 memory, got %d", len(listResp.Memories))
	}
	if got := listResp.Memories[0].AuthoredAt; got != past {
		t.Errorf("AuthoredAt = %d, want %d", got, past)
	}
}

// Doctor reports what each project's default mem_context costs an agent, and
// flags a project whose newest rules and session are long enough to dominate.
func TestDoctor_ReportsContextTokens(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	small := userRule("Indentation", "Use tabs")
	small.TaskType = "small"
	if _, err := s.Save(ctx, small); err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if i < 5 {
			big := userRule(fmt.Sprintf("Large rule %d", i), strings.Repeat(fmt.Sprintf("clause%d ", i), 500))
			big.TaskType = "big"
			if _, err := s.Save(ctx, big); err != nil {
				t.Fatal(err)
			}
		}
		mid := userRule("Medium", strings.Repeat("word ", 20))
		mid.TaskType = fmt.Sprintf("mid%d", i)
		if _, err := s.Save(ctx, mid); err != nil {
			t.Fatal(err)
		}
	}
	for kind, learned := range map[string]string{
		"session_summary": strings.Repeat("handoff ", 500), "error_resolution": "raise the limit",
	} {
		if _, err := s.Save(ctx, store.SaveRequest{TaskType: "big", Kind: kind, Title: kind, What: "w", Learned: learned}); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := s.Doctor(ctx, "unused")
	if err != nil {
		t.Fatal(err)
	}
	costs := rep.ContextTokens
	if len(costs) != 5 || costs[0].TaskType != "big" {
		t.Fatalf("context_tokens = %+v, want the 5 costliest projects, big first", costs)
	}

	// The estimate must describe the payload agents receive.
	bundle, err := s.Context(ctx, store.ContextRequest{TaskType: "big"})
	if err != nil {
		t.Fatal(err)
	}
	b := store.RenderContext("", bundle, time.Now())
	if got, want := costs[0].Total, len(b)*10/24; got != want {
		t.Errorf("total = %d, want %d for %d bytes", got, want, len(b))
	}

	var flagged []string
	for _, w := range rep.Warnings {
		if strings.Contains(w, "mem_context") {
			flagged = append(flagged, w)
		}
	}
	if len(flagged) != 1 || !strings.Contains(flagged[0], `"big"`) {
		t.Errorf("warnings = %q, want one naming only big", rep.Warnings)
	}
}
