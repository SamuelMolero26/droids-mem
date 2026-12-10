package store_test

import (
	"context"
	"database/sql"
	"strconv"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	_ "modernc.org/sqlite"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, _ := newTestStoreWithConn(t)
	return s
}

// newTestStoreWithConn also returns the raw *sql.DB backing the store, so
// tests can seed columns directly via SQL.
func newTestStoreWithConn(t *testing.T) (*store.Store, *sql.DB) {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Init(conn); err != nil {
		t.Fatalf("init schema: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return store.New(conn), conn
}

func validReq() store.SaveRequest {
	return store.SaveRequest{
		TaskType: "crm_upload",
		Kind:     "error_resolution",
		Title:    "HubSpot phone field mapping",
		What:     "Upload failed because target field was phone_number",
		Learned:  "Map Phone Number to phone",
		Tags:     "hubspot phone field-mapping",
	}
}

func TestSave_AutoGeneratesSessionID(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.SessionID = ""
	resp, _ := s.Save(context.Background(), req)
	if len(resp.SessionID) < 5 || resp.SessionID[:5] != "sess_" {
		t.Errorf("expected auto-generated sess_ id, got %q", resp.SessionID)
	}
}

func TestSave_UsesProvidedSessionID(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.SessionID = "sess_TESTID"
	resp, _ := s.Save(context.Background(), req)
	if resp.SessionID != "sess_TESTID" {
		t.Errorf("expected sess_TESTID, got %q", resp.SessionID)
	}
}

func TestSave_NormalizationCatchesDuplicate(t *testing.T) {
	s := newTestStore(t)
	s.Save(context.Background(), validReq())

	// Same content, different punctuation/case — should still be duplicate
	req := validReq()
	req.Title = "HUBSPOT PHONE FIELD MAPPING!!!"
	req.Learned = "map phone number to phone."
	resp, _ := s.Save(context.Background(), req)
	if resp.Status != "skipped" {
		t.Errorf("expected normalized duplicate to be skipped, got %q", resp.Status)
	}
}

// TestSave_Validation_TaskTypePathTraversal covers ADR-0029 SEC-1: task_type
// becomes a path segment in the shared-pool transport, so a slash or ".." is a
// traversal vector and must be rejected at the trust boundary (save + import).
func TestSave_Validation_TaskTypePathTraversal(t *testing.T) {
	s := newTestStore(t)
	for _, bad := range []string{"../etc", "a/b", ".."} {
		t.Run(bad, func(t *testing.T) {
			req := validReq()
			req.TaskType = bad
			_, err := s.Save(context.Background(), req)
			if ve := mustValidationError(t, err); ve.Field != "task_type" {
				t.Errorf("expected ValidationError on task_type, got field %q", ve.Field)
			}
		})
	}
}

func TestSave_DifferentKindNotDuplicate(t *testing.T) {
	s := newTestStore(t)
	s.Save(context.Background(), validReq())

	req := validReq()
	req.Kind = "task_pattern"
	resp, _ := s.Save(context.Background(), req)
	if resp.Status != "saved" {
		t.Errorf("different kind should not be duplicate, got %q", resp.Status)
	}
}

// ── M3: force overwrite + BM25 near-duplicate ────────────────────────────────

func TestSave_ForceInsert_WhenNoMatch(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Force = true
	resp, err := s.Save(context.Background(), req)
	if err != nil {
		t.Fatalf("force insert: %v", err)
	}
	if resp.Status != "saved" {
		t.Errorf("expected saved (no prior match), got %q", resp.Status)
	}
}

// TestSave_NearDuplicate_FTSOperatorsInContent verifies that Memory content
// containing FTS5 operator keywords (NOT/AND/OR/NEAR, col:filter) does not
// blow up the near-duplicate BM25 query. Pre-fix, nearDuplicateConn joined
// raw terms with " OR ", so a title like "NOT working" produced a query
// `not OR working` — `not` parses as the NOT operator → FTS5 syntax error
// or wrong row set.
func TestSave_NearDuplicate_FTSOperatorsInContent(t *testing.T) {
	s := newTestStore(t)
	hostile := store.SaveRequest{
		TaskType: "crm_upload",
		Kind:     "error_resolution",
		Title:    "NOT working when OR fails",
		What:     "AND clause triggered NEAR overflow in title:column",
		Learned:  "Avoid OR NOT NEAR in titles",
		Tags:     "fts operators",
	}
	if _, err := s.Save(context.Background(), hostile); err != nil {
		t.Fatalf("first save with operator keywords: %v", err)
	}
	// Second save with same operator-heavy tokens — exercises nearDuplicateConn
	// which builds an FTS query from req content. Must not error.
	paraphrase := hostile
	paraphrase.Title = "OR NEAR AND NOT keywords break query"
	paraphrase.Learned = "AND OR NOT NEAR tokens must be quoted"
	resp, err := s.Save(context.Background(), paraphrase)
	if err != nil {
		t.Fatalf("near-dup save with operator keywords must not error: %v", err)
	}
	if resp.Status != "saved" && resp.Status != "skipped" {
		t.Errorf("unexpected status %q", resp.Status)
	}
}

func TestSave_Validation_RequiredTextFields(t *testing.T) {
	fields := []struct {
		name  string
		blank func(*store.SaveRequest, string)
	}{
		{"title", func(r *store.SaveRequest, v string) { r.Title = v }},
		{"what", func(r *store.SaveRequest, v string) { r.What = v }},
		{"learned", func(r *store.SaveRequest, v string) { r.Learned = v }},
	}
	for _, f := range fields {
		for _, v := range []string{"", " \t\n"} {
			t.Run(f.name+"/"+strconv.Quote(v), func(t *testing.T) {
				req := validReq()
				f.blank(&req, v)
				assertRequiredSaveField(t, req, f.name)
			})
		}
	}
}

func TestSave_Validation_MissingTaskType(t *testing.T) {
	for _, v := range []string{"", " \t\n"} {
		t.Run(strconv.Quote(v), func(t *testing.T) {
			req := validReq()
			req.TaskType = v
			assertRequiredSaveField(t, req, "task_type")
		})
	}
}

func TestSave_Validation_InvalidKind(t *testing.T) {
	const message = "must be one of: error_resolution, task_pattern, user_rule, session_summary"
	for _, v := range []string{"", " \t\n", "bad_kind"} {
		t.Run(strconv.Quote(v), func(t *testing.T) {
			s := newTestStore(t)
			req := validReq()
			req.Kind = v
			_, err := s.Save(context.Background(), req)
			assertNoMemoryRows(t, s)
			ve := mustValidationError(t, err)
			if ve.Code != "" || ve.Field != "kind" || ve.Message != message || !ve.Retryable {
				t.Errorf("code=%q field=%q message=%q retryable=%t; want empty code, kind, %q, true",
					ve.Code, ve.Field, ve.Message, ve.Retryable, message)
			}
		})
	}
}

func assertRequiredSaveField(t *testing.T, req store.SaveRequest, field string) {
	t.Helper()
	s := newTestStore(t)
	_, err := s.Save(context.Background(), req)
	assertNoMemoryRows(t, s)
	ve := mustValidationError(t, err)
	if ve.Code != "" || ve.Field != field || ve.Message != "required" || !ve.Retryable {
		t.Errorf("code=%q field=%q message=%q retryable=%t; want empty code, %q, required, true",
			ve.Code, ve.Field, ve.Message, ve.Retryable, field)
	}
}

func assertNoMemoryRows(t *testing.T, s *store.Store) {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM memories`).Scan(&n); err != nil {
		t.Fatalf("count memories: %v", err)
	}
	if n != 0 {
		t.Errorf("memories rows = %d, want 0", n)
	}
}
