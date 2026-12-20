package store_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"strings"
	"testing"
)

// --- merged from share_test.go ---

// exportLines runs ExportShared into a buffer and decodes the JSONL back into
// SharedMemory rows, so tests assert on the actual wire output.
func exportLines(t *testing.T, s *store.Store) []store.SharedMemory {
	t.Helper()
	var buf bytes.Buffer
	if err := s.ExportShared(context.Background(), &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	var out []store.SharedMemory
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var m store.SharedMemory
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("decode export line: %v", err)
		}
		out = append(out, m)
	}
	return out
}

// TestShare_ExportOnlyShared proves the trust boundary: a personal-by-default
// save never leaks; only a memory promoted via SetScope('shared') exports.
func TestShare_ExportOnlyShared(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Default save is personal (ADR-0028) → excluded from export.
	if _, err := s.Save(ctx, validReq()); err != nil {
		t.Fatalf("save personal: %v", err)
	}
	if got := exportLines(t, s); len(got) != 0 {
		t.Fatalf("personal row leaked into export: %d rows", len(got))
	}

	// Promote a second memory and confirm exactly it exports.
	req := validReq()
	req.Title = "Shared lesson"
	req.Learned = "worth sharing"
	resp, err := s.Save(ctx, req)
	if err != nil {
		t.Fatalf("save sharable: %v", err)
	}
	found, err := s.SetScope(ctx, resp.ID, "shared")
	if err != nil || !found {
		t.Fatalf("SetScope shared: found=%v err=%v", found, err)
	}
	if got := exportLines(t, s); len(got) != 1 || got[0].Title != "Shared lesson" {
		t.Fatalf("export = %+v, want the one shared row", got)
	}
}

// TestShare_ImportDedupesAcrossSources proves cross-source dedupe is free: a
// second import of the same pool adds nothing (Layer-1 fingerprint match).
func TestShare_ImportDedupesAcrossSources(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Two identical lines + one blank + one malformed row.
	pool := `{"kind":"task_pattern","task_type":"go","title":"use errgroup","what":"for fan-out","learned":"errgroup bounds goroutine fan-out"}
{"kind":"task_pattern","task_type":"go","title":"use errgroup","what":"for fan-out","learned":"errgroup bounds goroutine fan-out"}

not json
`
	res, err := s.ImportShared(ctx, strings.NewReader(pool))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Imported != 1 || res.Skipped != 1 || res.Failed != 1 {
		t.Fatalf("first import = %+v, want imported=1 skipped=1 failed=1", res)
	}

	// Re-importing the same pool is idempotent — everything dedupes.
	res, err = s.ImportShared(ctx, strings.NewReader(pool))
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if res.Imported != 0 || res.Skipped != 2 || res.Failed != 1 {
		t.Fatalf("re-import = %+v, want imported=0 skipped=2 failed=1", res)
	}

	// Imported rows land shared, so they round-trip back out.
	if out := exportLines(t, s); len(out) != 1 {
		t.Fatalf("exported %d rows, want 1", len(out))
	}
}

// TestShare_ImportAcceptsOversizedCombinedPayload pins the legacy-row policy:
// an imported row over the combined cap (but within per-field caps) lands,
// while a local Save of the same content is still rejected by the cap.
func TestShare_ImportAcceptsOversizedCombinedPayload(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	row := store.SharedMemory{
		Kind:     "task_pattern",
		TaskType: "legacy_pool",
		Title:    strings.Repeat("t", 100),
		What:     strings.Repeat("w", 2000),
		Learned:  strings.Repeat("l", 4096),
		Tags:     "legacy",
	}
	line, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("marshal row: %v", err)
	}

	res, err := s.ImportShared(ctx, bytes.NewReader(append(line, '\n')))
	if err != nil {
		t.Fatalf("import row: %v", err)
	}
	if res.Imported != 1 || res.Skipped != 0 || res.Failed != 0 {
		t.Fatalf("import = %+v, want imported=1", res)
	}
	if rows := exportLines(t, s); len(rows) != 1 || rows[0].TaskType != row.TaskType {
		t.Fatalf("imported row did not round-trip: %+v", rows)
	}

	_, err = s.Save(ctx, store.SaveRequest{
		TaskType: row.TaskType,
		Kind:     row.Kind,
		Title:    row.Title,
		What:     row.What,
		Learned:  row.Learned,
		Tags:     row.Tags,
	})
	if ve := mustValidationError(t, err); ve.Code != "memory_payload_too_large" {
		t.Fatalf("local save code = %q, want memory_payload_too_large", ve.Code)
	}
}

// TestShare_ExportOrderIsContentStable proves export bytes depend only on
// content, not insert order or a per-machine clock — the property that keeps a
// git-tracked pool file diff-clean across teammates. Two stores get the same two
// shared memories in opposite insert order; their exports must be byte-identical.
func TestShare_ExportOrderIsContentStable(t *testing.T) {
	mk := func(order ...int) []byte {
		s := newTestStore(t)
		ctx := context.Background()
		// Fully distinct content so neither trips the near-duplicate gate — the
		// test is about ordering, so both rows must persist.
		a := validReq()
		a.Title, a.What, a.Learned, a.Tags = "alpha lesson", "redis cache eviction context", "prefer lru eviction", "redis caching"
		b := validReq()
		b.Title, b.What, b.Learned, b.Tags = "beta lesson", "postgres index tuning context", "add covering index", "postgres indexing"
		reqs := []store.SaveRequest{a, b}
		for _, i := range order {
			resp, err := s.Save(ctx, reqs[i])
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			if _, err := s.SetScope(ctx, resp.ID, "shared"); err != nil {
				t.Fatalf("scope: %v", err)
			}
		}
		var buf bytes.Buffer
		if err := s.ExportShared(ctx, &buf); err != nil {
			t.Fatalf("export: %v", err)
		}
		return buf.Bytes()
	}
	if !bytes.Equal(mk(0, 1), mk(1, 0)) {
		t.Fatal("export bytes differ by insert order — ordering is not content-stable")
	}
}

// TestSetScope_NotFound reports false for an unknown id so the CLI can exit 3.
func TestSetScope_NotFound(t *testing.T) {
	s := newTestStore(t)
	found, err := s.SetScope(context.Background(), "mem_nope", "shared")
	if err != nil {
		t.Fatalf("SetScope: %v", err)
	}
	if found {
		t.Fatal("SetScope reported found for a missing id")
	}
}

// --- merged from provenance_test.go ---

// TestRecordFiles_RoundTripAndDedup: RecordFiles persists paths under a
// session_id, the composite PK collapses repeat touches, and FilesForSession
// reads them back oldest-first.
func TestRecordFiles_RoundTripAndDedup(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if err := s.RecordFiles(ctx, "sess_1", []string{"a.go", "b.go"}); err != nil {
		t.Fatalf("RecordFiles: %v", err)
	}
	if err := s.RecordFiles(ctx, "sess_1", []string{"a.go", "c.go"}); err != nil { // a.go repeats
		t.Fatalf("RecordFiles again: %v", err)
	}

	got, err := s.FilesForSession(ctx, "sess_1")
	if err != nil {
		t.Fatalf("FilesForSession: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("files = %v, want 3 deduped", got)
	}
	// A different session never leaks into another's provenance.
	other, err := s.FilesForSession(ctx, "sess_2")
	if err != nil {
		t.Fatalf("FilesForSession sess_2: %v", err)
	}
	if len(other) != 0 {
		t.Errorf("sess_2 files = %v, want empty", other)
	}
}
