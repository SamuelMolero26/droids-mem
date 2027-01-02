package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	_ "modernc.org/sqlite"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Init(conn); err != nil {
		t.Fatalf("init schema: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return store.New(conn)
}

// okText pulls the single text payload out of a success tool result.
func okText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	if r.IsError || len(r.Content) != 1 {
		t.Fatalf("want one success content, got IsError=%v len=%d", r.IsError, len(r.Content))
	}
	tc, ok := r.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content not TextContent: %T", r.Content[0])
	}
	return tc.Text
}

func saveArgsFixture() saveArgs {
	return saveArgs{
		Kind:     "task_pattern",
		Title:    "Cache API responses with lru",
		What:     "wrapped the fetch function",
		Learned:  "@lru_cache on the fetcher, size 1000",
		TaskType: "handlertest",
	}
}

// mem_save must offer dry_run parity with the CLI: preview the outcome without
// persisting anything (AXI — MCP surface should not be strictly weaker).
func TestSaveHandler_DryRunDoesNotPersist(t *testing.T) {
	st := newTestStore(t)
	a := saveArgsFixture()
	a.DryRun = true

	res, err := saveHandler(st)(context.Background(), mcp.CallToolRequest{}, a)
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	var env struct {
		Status string `json:"status"`
		Would  string `json:"would"`
	}
	if err := json.Unmarshal([]byte(okText(t, res)), &env); err != nil {
		t.Fatalf("payload not JSON: %v", err)
	}
	if env.Status != "dry_run" || env.Would != "saved" {
		t.Fatalf("want status=dry_run would=saved, got %+v", env)
	}

	// Nothing persisted: a real search finds no rows.
	sr, err := st.Search(context.Background(), store.SearchRequest{Query: "lru cache", TaskType: "handlertest"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if sr.Total != 0 {
		t.Fatalf("dry-run persisted %d rows, want 0", sr.Total)
	}
}

// Browse-tier stubs disclose mem_get; an empty browse stays self-contained.
func TestContextHandler_BrowseDisclosesGet(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.Save(context.Background(), store.SaveRequest{
		TaskType: "helpctx", Kind: "error_resolution",
		Title: "Browse stub", What: "visible snippet here", Learned: "the lesson", Tags: "stub",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{TaskType: "helpctx"})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	got := okText(t, res)
	if !strings.Contains(got, "error_resolution[1]{id,title,snippet,age_days}:") || !strings.Contains(got, "\nhelp: mem_get") {
		t.Errorf("bundle = %q, want a browse table and mem_get disclosure", got)
	}

	empty, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{TaskType: "helpctx-empty"})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	if got := okText(t, empty); !strings.HasSuffix(got, "\nno lessons yet") {
		t.Errorf("empty bundle = %q, want an explicit empty state without help", got)
	}
}

func TestContextHandler_MintsSessionID(t *testing.T) {
	st := newTestStore(t)
	res, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{TaskType: "handlertest"})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	if got := okText(t, res); !regexp.MustCompile(`^session_id: sess_[0-9A-Z]{26}\n`).MatchString(got) {
		t.Fatalf("bundle = %q, want a minted session_id first", got)
	}
}

func TestContextHandler_StubbedSessionDisclosesGetWithoutBrowse(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.DB().Exec(`
		INSERT INTO memories
			(id, session_id, task_type, kind, title, what, learned, tags, fingerprint,
			 created_at, updated_at, scope, scrub_pattern_version, origin, authored_at)
		VALUES (?, 'sess_legacy', 'legacy_session', 'session_summary', 'Legacy summary',
		        'legacy context', ?, '', ?, 1, 1, 'personal', 1, 'manual', 1)
	`, "mem_00000000000000000000000001", strings.Repeat("<", 7000), strings.Repeat("f", 64)); err != nil {
		t.Fatalf("seed legacy session: %v", err)
	}

	res, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{
		TaskType: "legacy_session",
		Mode:     string(store.ModeRefresh),
	})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	got := okText(t, res)
	if !strings.Contains(got, "last_session[1]{id,title,age_days}:\n  00000001,Legacy summary,") || !strings.Contains(got, "\nhelp: mem_get") {
		t.Fatalf("bundle = %q, want the session as a stub with mem_get disclosure", got)
	}
}

func TestContextHandler_RejectsOversizedSessionID(t *testing.T) {
	st := newTestStore(t)
	res, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{
		TaskType:  "handlertest",
		SessionID: strings.Repeat("s", store.MaxSessionIDLen+1),
	})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	if !res.IsError || !strings.Contains(errText(t, res), "session_id") {
		t.Fatalf("oversized session_id was not rejected: %+v", res)
	}
}

func TestGetHandler_NotFound(t *testing.T) {
	st := newTestStore(t)
	res, err := getHandler(st)(context.Background(), mcp.CallToolRequest{}, getArgs{ID: "mem_DOESNOTEXIST"})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	if !res.IsError {
		t.Fatalf("want error result for missing id")
	}
}

func TestGetHandler_ReadOnlyWithShortIDAndRelations(t *testing.T) {
	ctx := t.Context()
	st := newTestStore(t).ForProject("handlertest")
	req := store.SaveRequest{
		TaskType: "handlertest", Kind: "user_rule", Title: "Indentation",
		What: "project source files", Learned: "Use tabs not spaces",
	}
	first, err := st.Save(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Learned = "Use spaces not tabs"
	second, err := st.Save(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.Judge(ctx, store.JudgeRequest{ID: second.ID, OtherID: first.ID, Verdict: "conflicts"})
	if err != nil {
		t.Fatal(err)
	}

	shortID := store.ShortID(first.ID)
	res, err := getHandler(st)(ctx, mcp.CallToolRequest{}, getArgs{ID: shortID})
	if err != nil {
		t.Fatal(err)
	}
	var got store.Memory
	if err := json.Unmarshal([]byte(okText(t, res)), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != shortID || got.Learned != "Use tabs not spaces" || len(got.Related) != 1 ||
		got.Related[0].ID != store.ShortID(second.ID) || got.Related[0].Verdict != "conflicts" {
		t.Fatalf("mem_get payload lost the lesson or its relation: %+v", got)
	}
	row, err := st.GetRow(ctx, first.ID)
	if err != nil || row == nil {
		t.Fatalf("verify persisted row: %v, %v", row, err)
	}
	if row.ExpandCount != 0 || row.LastExpandedAt != 0 {
		t.Fatalf("mem_get changed stored expansion signals: count=%d, timestamp=%d", row.ExpandCount, row.LastExpandedAt)
	}
}

// Corpus recent_sessions is the agent-facing recency timeline: manual
// summaries (the only kind MCP mem_save produces) must appear alongside
// autos, newest first, each labeled with its origin. A non-summary memory
// must never appear even when it is the newest row.
func TestCorpusHandler_IncludesManualSummariesNewerThanAutos(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	auto, err := st.Save(ctx, store.SaveRequest{
		TaskType: "crm_upload", Kind: "session_summary",
		Title: "Auto nightly session recap", What: "flushed session context",
		Learned: "checkpoint pipeline state for the next run alpha",
		Origin:  "auto",
	})
	if err != nil {
		t.Fatalf("seed auto: %v", err)
	}
	manual, err := st.Save(ctx, store.SaveRequest{
		TaskType: "crm_upload", Kind: "session_summary",
		Title: "Manual upload retry recap", What: "investigated the gateway timeout",
		Learned: "cap CRM batch uploads at 200 rows to dodge the gateway timeout beta",
	})
	if err != nil {
		t.Fatalf("seed manual: %v", err)
	}
	noise, err := st.Save(ctx, store.SaveRequest{
		TaskType: "crm_upload", Kind: "task_pattern",
		Title: "Newest row but not a summary", What: "a reusable fix",
		Learned: "pattern lesson unrelated to session recaps gamma",
	})
	if err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	// Pin created_at: Save stamps time.Now(), so same-second rows would tie.
	// noise is newest overall and must still be excluded by the kind filter.
	for id, ts := range map[string]int64{auto.ID: 100, manual.ID: 300, noise.ID: 400} {
		if _, err := st.DB().Exec(`UPDATE memories SET created_at = ?, updated_at = ? WHERE id = ?`, ts, ts, id); err != nil {
			t.Fatalf("pin %s: %v", id, err)
		}
	}

	res, err := corpusHandler(st.ForProject("crm_upload"))(ctx, mcp.CallToolRequest{}, corpusArgs{})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	var resp corpusResponse
	if err := json.Unmarshal([]byte(okText(t, res)), &resp); err != nil {
		t.Fatalf("payload not JSON: %v", err)
	}
	if len(resp.RecentSessions) != 2 {
		t.Fatalf("want 2 session summaries, got %d: %+v", len(resp.RecentSessions), resp.RecentSessions)
	}
	first, second := resp.RecentSessions[0], resp.RecentSessions[1]
	if first.Title != "Manual upload retry recap" || first.Origin != "manual" {
		t.Errorf("recent[0] = %+v, want the newer manual summary with origin=manual", first)
	}
	if second.Title != "Auto nightly session recap" || second.Origin != "auto" {
		t.Errorf("recent[1] = %+v, want the older auto summary with origin=auto", second)
	}
	if first.CreatedAt <= second.CreatedAt {
		t.Errorf("recent_sessions not newest-first: %d then %d", first.CreatedAt, second.CreatedAt)
	}
}

// Cross-project search is discovery only: mem_get refuses other projects' ids,
// so neither the hint nor the refusal may send the agent into a dead end.
func TestCrossProjectSearch_HintMatchesGetAccess(t *testing.T) {
	op := newTestStore(t)
	ctx := t.Context()
	foreign, err := op.Save(ctx, store.SaveRequest{
		TaskType: "kyoto-trip", Kind: "task_pattern",
		Title: "Ryokan booking", What: "booked", Learned: "reserve the tea ceremony early",
	})
	if err != nil {
		t.Fatal(err)
	}
	st := op.ForProject("billing")

	res, err := searchHandler(st)(ctx, mcp.CallToolRequest{}, searchArgs{Query: "ryokan", AllProjects: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := okText(t, res); !strings.HasPrefix(got, "results[1 of 1]{id,task_type,") || !strings.Contains(got, "only the bound project") {
		t.Fatalf("cross-project search = %q, want the project named and mem_get limited to the bound one", got)
	}

	res, err = getHandler(st)(ctx, mcp.CallToolRequest{}, getArgs{ID: foreign.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(errText(t, res), "not found in the bound project") {
		t.Fatalf("foreign get = %+v, want a refusal naming the bound project", res)
	}
}

// mem_corpus is the bound project's session list and nothing else: filtered
// before the limit (a newer foreign recap must not displace limit=1), each id
// opens with one mem_get, and an unbound host is refused.
func TestCorpusHandler_ProjectRecapsOpenDirectly(t *testing.T) {
	op := newTestStore(t)
	ctx := t.Context()
	recap := func(project, learned string, ts int64) string {
		t.Helper()
		m, err := op.Save(ctx, store.SaveRequest{
			TaskType: project, Kind: "session_summary", Title: project + " recap", What: "session", Learned: learned,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := op.DB().Exec(`UPDATE memories SET created_at = ?, updated_at = ? WHERE id = ?`, ts, ts, m.ID); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	mine := recap("crm_upload", "cap uploads at 200 rows", 100)
	recap("kyoto-trip", "reserve the tea ceremony", 200)
	st := op.ForProject("crm_upload")

	res, err := corpusHandler(st)(ctx, mcp.CallToolRequest{}, corpusArgs{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"task_type":"crm_upload","recent_sessions":[{"id":"` + store.ShortID(mine) + `","title":"crm_upload recap","created_at":100,"origin":"manual"}]}`
	if got := okText(t, res); got != want {
		t.Fatalf("corpus = %s\nwant %s", got, want)
	}
	got, err := getHandler(st)(ctx, mcp.CallToolRequest{}, getArgs{ID: store.ShortID(mine)})
	if err != nil || got.IsError {
		t.Errorf("recap id does not open with mem_get: %+v, %v", got, err)
	}

	res, err = corpusHandler(op.ForProject("empty"))(ctx, mcp.CallToolRequest{}, corpusArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if got := okText(t, res); got != `{"task_type":"empty","recent_sessions":[]}` {
		t.Errorf("project without sessions = %s, want an explicit empty list", got)
	}

	res, err = corpusHandler(op.ForProject(""))(ctx, mcp.CallToolRequest{}, corpusArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(errText(t, res), "project_unbound") {
		t.Errorf("unbound corpus = %+v, want project_unbound", res)
	}
}
