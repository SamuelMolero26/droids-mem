package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	_ "modernc.org/sqlite"
	"reflect"
	"strconv"
	"testing"
)

// --- merged from save_test.go ---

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

// --- merged from save_slug_test.go ---

func ttReq(taskType, title, learned string) store.SaveRequest {
	return store.SaveRequest{
		TaskType: taskType,
		Kind:     "task_pattern",
		Title:    title,
		What:     "context for " + title,
		Learned:  learned,
	}
}

// A save whose task_type differs from an existing one only by separator/case
// (droids_mem vs droids-mem) is silent fragmentation — the response must point
// the agent back at the established slug.
func TestSave_TaskTypeHint_SeparatorNearMiss(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Save(ctx, ttReq("droids-mem", "Alpha lesson about caching", "cache the fetcher")); err != nil {
		t.Fatalf("seed 1: %v", err)
	}
	if _, err := s.Save(ctx, ttReq("droids-mem", "Bravo lesson on retries", "backoff exponentially")); err != nil {
		t.Fatalf("seed 2: %v", err)
	}

	resp, err := s.Save(ctx, ttReq("droids_mem", "Charlie lesson on indexes", "add composite index"))
	if err != nil {
		t.Fatalf("near-miss save: %v", err)
	}
	if resp.TaskTypeHint != "droids-mem" {
		t.Fatalf("want hint droids-mem, got %q", resp.TaskTypeHint)
	}
}

// The established slug must never be redirected to a stray spelling: saving
// under droids-mem (the majority) while one droids_mem row exists is canonical.
func TestSave_TaskTypeHint_DominantSlugNoHint(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Save(ctx, ttReq("droids-mem", "Alpha lesson about caching", "cache the fetcher")); err != nil {
		t.Fatalf("seed 1: %v", err)
	}
	if _, err := s.Save(ctx, ttReq("droids-mem", "Bravo lesson on retries", "backoff exponentially")); err != nil {
		t.Fatalf("seed 2: %v", err)
	}
	if _, err := s.Save(ctx, ttReq("droids_mem", "Charlie lesson on indexes", "add composite index")); err != nil {
		t.Fatalf("stray seed: %v", err)
	}

	resp, err := s.Save(ctx, ttReq("droids-mem", "Delta lesson on locks", "prefer per-account locks"))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if resp.TaskTypeHint != "" {
		t.Fatalf("dominant slug must not hint toward stray, got %q", resp.TaskTypeHint)
	}
}

// With equal counts the older spelling is the established one, whichever
// separator it uses, so the two spellings never point at each other.
func TestSave_TaskTypeHint_TiePointsAtOlderSlug(t *testing.T) {
	for _, tc := range []struct{ older, newer string }{
		{"stable-repo", "stable_repo"},
		{"stable_repo", "stable-repo"},
	} {
		t.Run(tc.older, func(t *testing.T) {
			s := newTestStore(t)
			for _, step := range []struct{ taskType, title, learned, wantHint string }{
				{tc.older, "Alpha lesson about caching", "cache the fetcher", ""},
				{tc.newer, "Bravo lesson on retries", "backoff exponentially", tc.older}, // 1-1
				{tc.newer, "Charlie lesson on indexes", "add composite index", ""},       // 1-2
				{tc.older, "Delta lesson on locks", "prefer per-account locks", ""},      // 2-2
			} {
				resp, err := s.Save(t.Context(), ttReq(step.taskType, step.title, step.learned))
				if err != nil {
					t.Fatalf("save %q: %v", step.title, err)
				}
				if resp.TaskTypeHint != step.wantHint {
					t.Errorf("save %q under %s: hint = %q, want %q", step.title, step.taskType, resp.TaskTypeHint, step.wantHint)
				}
			}
		})
	}
}

func TestSave_TaskTypeHint_NewProjectNoHint(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Save(ctx, ttReq("droids-mem", "Alpha lesson about caching", "cache the fetcher")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	resp, err := s.Save(ctx, ttReq("unrelated-crm", "Echo lesson on uploads", "map phone field"))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if resp.TaskTypeHint != "" {
		t.Fatalf("genuinely new project must not hint, got %q", resp.TaskTypeHint)
	}
}

// --- merged from save_project_test.go ---

func TestSave_ProjectIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, firstTitle, secondTitle string
	}{
		{"punctuation", "my.repo", "myrepo", "Database policy", "Database policy"},
		{"word order", "redis", "cache", "cache notes", "redis notes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			a := validReq()
			a.TaskType, a.Title = tc.first, tc.firstTitle
			one, err := s.Save(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.GetRow(ctx, one.ID)
			if err != nil {
				t.Fatal(err)
			}
			b := a
			b.TaskType, b.Title, b.What = tc.second, tc.secondTitle, "Second project"
			b.DryRun = true
			preview, err := s.Save(ctx, b)
			if err != nil || preview.Status != "saved" || preview.MatchedID != "" {
				t.Errorf("foreign preview match: %+v, %v", preview, err)
			}
			b.DryRun, b.Force = false, true
			two, err := s.Save(ctx, b)
			if err != nil || two.Status != "saved" || two.ID == one.ID {
				t.Errorf("foreign force match: %+v, %v", two, err)
			}
			after, err := s.GetRow(ctx, one.ID)
			if err != nil || after == nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("foreign row changed: before=%+v after=%+v err=%v", before, after, err)
			}
			b.What = "Second project correction"
			update, err := s.Save(ctx, b)
			if err != nil || update.Status != "updated" || update.ID != two.ID {
				t.Fatalf("local force: %+v, %v", update, err)
			}
			b.Force = false
			dup, err := s.Save(ctx, b)
			if err != nil || dup.Status != "skipped" || dup.MatchedID != two.ID {
				t.Fatalf("local duplicate: %+v, %v", dup, err)
			}
		})
	}
}

func TestProjectIsolation_RescrubAndExport(t *testing.T) {
	ctx := t.Context()
	export := func(first, second string) []byte {
		t.Helper()
		s := newTestStore(t)
		for _, project := range []string{first, second} {
			req := validReq()
			req.TaskType, req.Scope, req.AuthoredAt = project, "shared", 86400
			if r, err := s.Save(ctx, req); err != nil || r.Status != "saved" {
				t.Fatalf("seed %s: %+v, %v", project, r, err)
			}
		}
		if _, err := store.Migrate(ctx, s, true); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := s.ExportShared(ctx, &buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	forward := export("a.b", "ab")
	if bytes.Count(forward, []byte("\n")) != 2 || !bytes.Equal(forward, export("ab", "a.b")) {
		t.Fatalf("unstable or incomplete export: %s", forward)
	}
	peer := newTestStore(t)
	for _, want := range []store.ImportResult{{Imported: 2}, {Skipped: 2}} {
		if got, err := peer.ImportShared(ctx, bytes.NewReader(forward)); err != nil || got != want {
			t.Fatalf("import = %+v, %v; want %+v", got, err, want)
		}
	}
}

// --- merged from save_origin_test.go ---

// newStoreWithDB is like newTestStore but also hands back the conn so origin
// eviction tests can seed controlled rows and inspect the table directly.
func newStoreWithDB(t *testing.T) (*store.Store, *sql.DB) {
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

func countAuto(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(
		`SELECT COUNT(*) FROM memories WHERE kind='session_summary' AND origin='auto'`,
	).Scan(&n); err != nil {
		t.Fatalf("count auto: %v", err)
	}
	return n
}

func rowExists(t *testing.T, conn *sql.DB, id string) bool {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM memories WHERE id=?`, id).Scan(&n); err != nil {
		t.Fatalf("exists %s: %v", id, err)
	}
	return n == 1
}

// seedSummary inserts a controlled session_summary directly, so origin,
// created_at, and expand state are deterministic (Save would collide created_at
// across same-second calls and risk near-dup suppression of synthetic rows).
func seedSummary(t *testing.T, conn *sql.DB, id, origin, taskType string, createdAt int64, expandCount int) {
	t.Helper()
	var last sql.NullInt64
	if expandCount > 0 {
		last = sql.NullInt64{Int64: createdAt, Valid: true}
	}
	_, err := conn.Exec(`
		INSERT INTO memories
			(id, session_id, task_type, kind, title, what, learned, tags, fingerprint,
			 created_at, updated_at, scope, scrub_pattern_version, origin, expand_count, last_expanded_at)
		VALUES (?, 'sess', ?, 'session_summary', ?, 'w', ?, '', ?, ?, ?, 'personal', 1, ?, ?, ?)`,
		id, taskType, "t_"+id, "l_"+id, "fp_"+id, createdAt, createdAt, origin, expandCount, last)
	if err != nil {
		t.Fatalf("seed %s summary %s: %v", origin, id, err)
	}
}

func seedAuto(t *testing.T, conn *sql.DB, id string, createdAt int64, expandCount int) {
	t.Helper()
	seedSummary(t, conn, id, "auto", "claude_session", createdAt, expandCount)
}

func autoReq(title string) store.SaveRequest {
	return store.SaveRequest{
		TaskType: "claude_session",
		Kind:     "session_summary",
		Title:    title,
		What:     "session context body",
		Learned:  "what to remember next time: " + title,
		Origin:   "auto",
	}
}

func TestSave_DefaultOriginIsManual(t *testing.T) {
	s, conn := newStoreWithDB(t)
	resp, err := s.Save(context.Background(), validReq())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	var origin string
	if err := conn.QueryRow(`SELECT origin FROM memories WHERE id=?`, resp.ID).Scan(&origin); err != nil {
		t.Fatalf("read origin: %v", err)
	}
	if origin != "manual" {
		t.Errorf("default origin = %q, want manual", origin)
	}
}

// 30 seeded autos + one fresh save (newest) = 31; budget M=30 evicts exactly the
// oldest, leaving 30.
func TestSave_AutoBudgetEvictsOldest(t *testing.T) {
	s, conn := newStoreWithDB(t)
	for i := range 30 {
		seedAuto(t, conn, fmt.Sprintf("auto_%d", 1000+i), int64(1000+i), 0)
	}
	if _, err := s.Save(context.Background(), autoReq("the newest run")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := countAuto(t, conn); got != 30 {
		t.Fatalf("auto count = %d, want 30", got)
	}
	if rowExists(t, conn, "auto_1000") {
		t.Error("oldest auto (auto_1000) should have been evicted")
	}
	if !rowExists(t, conn, "auto_1029") {
		t.Error("recent auto (auto_1029) should have survived")
	}
}

func TestSave_AutoEvictionIgnoresExpansion(t *testing.T) {
	s, conn := newStoreWithDB(t)
	for i := range 30 {
		expand := 0
		if i == 0 {
			expand = 1
		}
		seedAuto(t, conn, fmt.Sprintf("auto_%d", 1000+i), int64(1000+i), expand)
	}
	if _, err := s.Save(context.Background(), autoReq("newest run")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := countAuto(t, conn); got != 30 {
		t.Fatalf("auto count = %d, want 30", got)
	}
	if rowExists(t, conn, "auto_1000") {
		t.Error("opening the oldest recap should not protect it from eviction")
	}
	if !rowExists(t, conn, "auto_1001") {
		t.Error("the next recap should survive")
	}
}

func TestSave_AutoBudgetPreservesSharedAndOtherProjects(t *testing.T) {
	s, conn := newStoreWithDB(t)
	for i := range 30 {
		seedAuto(t, conn, fmt.Sprintf("auto_%d", 1000+i), int64(1000+i), 0)
	}
	seedSummary(t, conn, "outside_project", "auto", "other_project", 100, 0)
	seedSummary(t, conn, "manual", "manual", "claude_session", 150, 0)
	seedAuto(t, conn, "shared", 200, 0)
	if _, err := conn.Exec(`UPDATE memories SET scope = 'shared' WHERE id = 'shared'`); err != nil {
		t.Fatalf("set shared scope: %v", err)
	}
	if _, err := s.ForProject("claude_session").Save(context.Background(), autoReq("newest run")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	for _, id := range []string{"outside_project", "manual", "shared"} {
		if !rowExists(t, conn, id) {
			t.Errorf("recap %q is outside the eviction scope", id)
		}
	}
	if got := countAuto(t, conn); got != 32 {
		t.Errorf("auto count = %d, want 30 local personal recaps plus two exempt recaps", got)
	}
}

func TestSave_AutoEvictionPrefersOlderRecapFromSameSession(t *testing.T) {
	s, conn := newStoreWithDB(t)
	for i := range 30 {
		seedAuto(t, conn, fmt.Sprintf("auto_%d", 1000+i), int64(1000+i), 0)
	}
	if _, err := conn.Exec(`UPDATE memories SET session_id = id WHERE id NOT IN ('auto_1015', 'auto_1016')`); err != nil {
		t.Fatalf("set distinct sessions: %v", err)
	}
	if _, err := conn.Exec(`UPDATE memories SET created_at = 1015 WHERE id = 'auto_1016'`); err != nil {
		t.Fatalf("set same-second recording time: %v", err)
	}
	if _, err := s.Save(context.Background(), autoReq("newest run")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if rowExists(t, conn, "auto_1015") {
		t.Error("evict the older recap in the session, using the ID to break the time tie")
	}
	for _, id := range []string{"auto_1000", "auto_1016"} {
		if !rowExists(t, conn, id) {
			t.Errorf("latest recap %q in its session should survive", id)
		}
	}
}

func TestRecentSessions_ReturnsAutoNewestFirst(t *testing.T) {
	s, conn := newStoreWithDB(t)
	seedSummary(t, conn, "auto_old", "auto", "claude_session", 100, 0)
	seedSummary(t, conn, "auto_new", "auto", "claude_session", 300, 0)
	seedSummary(t, conn, "auto_mid", "auto", "claude_session", 200, 0)
	seedSummary(t, conn, "manual_x", "manual", "crm_upload", 250, 0) // must be excluded

	resp, err := s.RecentSessions(context.Background(), 10)
	if err != nil {
		t.Fatalf("RecentSessions: %v", err)
	}
	want := []string{"auto_new", "auto_mid", "auto_old"}
	if len(resp.Sessions) != len(want) {
		t.Fatalf("got %d sessions, want %d (manual must be excluded)", len(resp.Sessions), len(want))
	}
	for i, id := range want {
		if resp.Sessions[i].ID != id {
			t.Errorf("session[%d] = %q, want %q (recency order)", i, resp.Sessions[i].ID, id)
		}
	}
}

// Manual retention is scoped to origin='manual': saving a manual summary that
// trips the per-task_type newest-5 cap must never evict auto summaries (separate
// budget).
func TestSave_ManualPruneIgnoresAuto(t *testing.T) {
	s, conn := newStoreWithDB(t)
	seedAuto(t, conn, "auto_a", 500, 0)
	seedAuto(t, conn, "auto_b", 501, 0)
	// 5 manual summaries already at the cap in crm_upload.
	for i := range 5 {
		seedSummary(t, conn, fmt.Sprintf("manual_%d", i), "manual", "crm_upload", int64(600+i), 0)
	}

	// One more distinct manual save → 6 manual → manual prune evicts oldest to 5.
	req := store.SaveRequest{
		TaskType: "crm_upload",
		Kind:     "session_summary",
		Title:    "fresh manual recap of the upload retry",
		What:     "investigated the timeout and adjusted batch size",
		Learned:  "cap CRM batch uploads at 200 rows to dodge the gateway timeout",
	}
	if _, err := s.Save(context.Background(), req); err != nil {
		t.Fatalf("manual save: %v", err)
	}

	var manual int
	if err := conn.QueryRow(
		`SELECT COUNT(*) FROM memories WHERE kind='session_summary' AND origin='manual' AND task_type='crm_upload'`,
	).Scan(&manual); err != nil {
		t.Fatalf("count manual: %v", err)
	}
	if manual != 5 {
		t.Errorf("manual summaries = %d, want 5 (per-task_type cap)", manual)
	}
	if got := countAuto(t, conn); got != 2 {
		t.Errorf("auto summaries = %d, want 2 (untouched by manual prune)", got)
	}
}

func TestSave_InvalidOriginRejected(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Origin = "bogus"
	_, err := s.Save(context.Background(), req)
	var ve *store.ValidationError
	if !errors.As(err, &ve) || ve.Field != "origin" {
		t.Fatalf("expected origin ValidationError, got %v", err)
	}
}

// --- merged from save_supersede_test.go ---

// userRule returns a user_rule save request with the given title/learned so
// supersession tests can build distinct-but-related rules.
func userRule(title, learned string) store.SaveRequest {
	return store.SaveRequest{
		TaskType: "go_style",
		Kind:     "user_rule",
		Title:    title,
		What:     "preference stated during review",
		Learned:  learned,
		Tags:     "go style indentation",
	}
}

func searchHits(t *testing.T, s *store.Store, query string) []store.SearchResult {
	t.Helper()
	resp, err := s.Search(context.Background(), store.SearchRequest{Query: query, TaskType: "go_style"})
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return resp.Results
}

func containsID(results []store.SearchResult, id string) bool {
	for _, r := range results {
		if r.ID == id {
			return true
		}
	}
	return false
}

// TestSave_Supersede_DeletesTarget: a save naming supersedes=<id> hard-deletes
// the target on successful insert and echoes the deleted id (ADR-0018).
func TestSave_Supersede_DeletesTarget(t *testing.T) {
	s := newTestStore(t)
	old, err := s.Save(context.Background(), userRule("indent rule", "use tabs for indentation in go"))
	if err != nil {
		t.Fatalf("save target: %v", err)
	}

	req := userRule("indent rule v2", "use four spaces and never hard tabs")
	req.Supersedes = old.ID
	resp, err := s.Save(context.Background(), req)
	if err != nil {
		t.Fatalf("supersede save: %v", err)
	}
	if resp.Status != "saved" {
		t.Fatalf("expected saved, got %q", resp.Status)
	}
	if resp.Superseded != old.ID {
		t.Errorf("expected superseded=%q, got %q", old.ID, resp.Superseded)
	}
	// "tabs" lived only in the old rule — it must be gone from the index.
	if hits := searchHits(t, s, "tabs"); containsID(hits, old.ID) {
		t.Errorf("superseded row %q still present in search", old.ID)
	}
}

// TestSave_Supersede_NoDeleteWhenSkipped: when the new save is deduped away by
// some OTHER row, the insert never lands, so the supersede target survives.
func TestSave_Supersede_NoDeleteWhenSkipped(t *testing.T) {
	s := newTestStore(t)
	target, err := s.Save(context.Background(), userRule("naming rule", "use Co. not Company in titles"))
	if err != nil {
		t.Fatalf("save target: %v", err)
	}
	// An unrelated rule the new save will collide with (exact fingerprint twin).
	blocker := userRule("indent rule", "use four spaces for indentation in go")
	if _, err := s.Save(context.Background(), blocker); err != nil {
		t.Fatalf("save blocker: %v", err)
	}

	dup := blocker             // identical title+learned+kind+task_type => same fingerprint
	dup.Supersedes = target.ID // ...but it claims to supersede the unrelated target
	resp, err := s.Save(context.Background(), dup)
	if err != nil {
		t.Fatalf("dup supersede save: %v", err)
	}
	if resp.Status != "skipped" {
		t.Fatalf("expected skipped, got %q", resp.Status)
	}
	if resp.Superseded != "" {
		t.Errorf("no insert happened, so nothing should be superseded; got %q", resp.Superseded)
	}
	if hits := searchHits(t, s, "Company"); !containsID(hits, target.ID) {
		t.Errorf("target %q was deleted despite the save being skipped", target.ID)
	}
}

// TestSave_Supersede_TargetExemptFromDedupe: the named target is about to be
// replaced, so it is not offered for judgment. The control proves the exemption
// is load-bearing: the same save WITHOUT supersedes surfaces it.
func TestSave_Supersede_TargetExemptFromDedupe(t *testing.T) {
	base := userRule("use spaces for indentation in go files",
		"prefer spaces over hard tabs across the whole go codebase always")
	reworded := userRule("use spaces for indentation in go files now",
		"prefer spaces over hard tabs across the whole go codebase always")

	control := newTestStore(t)
	mustSave(t, control, base)
	if res := mustSave(t, control, reworded); len(res.Related) != 1 {
		t.Fatalf("control: want the base rule as related, got %+v", res)
	}

	// Real path: naming the target as supersedes exempts it -> save lands, target deleted.
	s := newTestStore(t)
	old, err := s.Save(context.Background(), base)
	if err != nil {
		t.Fatalf("save base: %v", err)
	}
	req := reworded
	req.Supersedes = old.ID
	resp, err := s.Save(context.Background(), req)
	if err != nil {
		t.Fatalf("supersede save: %v", err)
	}
	if resp.Status != "saved" {
		t.Errorf("exempted target should let the save land; got %q (reason %q)", resp.Status, resp.Reason)
	}
	if resp.Superseded != old.ID {
		t.Errorf("expected superseded=%q, got %q", old.ID, resp.Superseded)
	}
}
