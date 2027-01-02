package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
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
		Title: "Browse stub", What: "the story", Learned: "the lesson", Tags: "stub",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := contextHandler(st)(context.Background(), mcp.CallToolRequest{}, contextArgs{TaskType: "helpctx"})
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	got := okText(t, res)
	if !strings.Contains(got, "error_resolution[1]{id,title,age_days}:") || !strings.Contains(got, "\nhelp: mem_get") {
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
	`, "mem_00000000000000000000000001", strings.Repeat("<", store.MaxContextPayloadBytes), strings.Repeat("f", 64)); err != nil {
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

// Storage and telemetry fields cost an agent tokens and tell it nothing.
func TestGetHandler_SendsOnlyAgentFields(t *testing.T) {
	st := newTestStore(t)
	m, err := st.Save(t.Context(), store.SaveRequest{
		TaskType: "crm_upload", Kind: "user_rule", Title: "T", What: "W", Learned: "L", Tags: "a",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := getHandler(st)(t.Context(), mcp.CallToolRequest{}, getArgs{ID: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(okText(t, res)), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"authored_at", "id", "kind", "learned", "scope", "tags", "task_type", "title", "what"}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("mem_get keys = %v, want %v", keys, want)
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

// An agent can pin, see what is pinned, and get out of a full set of pins using
// only what the tools return.
func TestPinHandler(t *testing.T) {
	ctx := t.Context()
	base := newTestStore(t)
	st := base.ForProject("pins")
	var ids []string
	for i := range 7 {
		r, err := st.Save(ctx, store.SaveRequest{TaskType: "pins", Kind: "user_rule",
			Title: fmt.Sprintf("Rule %d", i), What: "w", Learned: fmt.Sprintf("Do thing %d.", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, store.ShortID(r.ID))
	}
	pin := func(id string, pinned *bool) *mcp.CallToolResult {
		t.Helper()
		res, err := pinHandler(st)(ctx, mcp.CallToolRequest{}, pinArgs{ID: id, Pinned: pinned})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	rules := func() string {
		t.Helper()
		res, err := contextHandler(st)(ctx, mcp.CallToolRequest{}, contextArgs{TaskType: "pins", Mode: "refresh"})
		if err != nil {
			t.Fatal(err)
		}
		return okText(t, res)
	}
	if strings.Contains(rules(), "pinned") {
		t.Error("an unused feature costs tokens")
	}
	if got := okText(t, pin(ids[0], nil)); got != `{"status":"pinned","id":"`+ids[0]+`"}` {
		t.Errorf("pin = %s", got)
	}
	table := rules()
	first := strings.Split(table, "\n")[2]
	if !strings.Contains(table, ",pinned") || !strings.Contains(first, ids[0]) || !strings.Contains(first, "Do thing 0.") || !strings.Contains(first, "yes") {
		t.Errorf("the pinned rule must lead, in full and marked: %s", table)
	}
	got, err := getHandler(st)(ctx, mcp.CallToolRequest{}, getArgs{ID: ids[0]})
	if err != nil || !strings.Contains(okText(t, got), `"pinned":true`) {
		t.Errorf("mem_get hides the pin: %v", err)
	}
	for _, id := range ids[1:5] {
		okText(t, pin(id, nil))
	}
	full := pin(ids[5], nil)
	text := full.Content[0].(mcp.TextContent).Text
	if !full.IsError || !strings.Contains(text, "pin_limit") || !strings.Contains(text, ids[3]) || !strings.Contains(text, "Rule 3") {
		t.Errorf("a full set must name the current pins: %s", text)
	}
	off := false
	if got := okText(t, pin(ids[3], &off)); !strings.Contains(got, `"unpinned"`) {
		t.Errorf("unpin = %s", got)
	}
	okText(t, pin(ids[5], nil))
	if !pin("mem_missing", nil).IsError {
		t.Error("pinned a missing memory")
	}
}

// contextText returns what an agent reads from mem_context.
func contextText(t *testing.T, st *store.Store, mode string) string {
	t.Helper()
	res, err := contextHandler(st)(t.Context(), mcp.CallToolRequest{}, contextArgs{TaskType: "limits", Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	return okText(t, res)
}

func saveLimits(t *testing.T, st *store.Store, kind, title, what, learned string) string {
	t.Helper()
	r, err := st.Save(t.Context(), store.SaveRequest{TaskType: "limits", Kind: kind, Title: title, What: what, Learned: learned})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

// The limit counts the bytes an agent receives: <, > and & are one byte each.
func TestContextHandler_LargeRulesKeepTheirText(t *testing.T) {
	st := newTestStore(t)
	var bodies []string
	for i := range 5 {
		bodies = append(bodies, fmt.Sprintf("rule%d ", i)+strings.Repeat("<a&b>", 640))
		saveLimits(t, st, "user_rule", fmt.Sprintf("Rule %d", i), "w", bodies[i])
	}
	for _, mode := range []string{"orient", "deep", "refresh"} {
		text := contextText(t, st, mode)
		for i, body := range bodies {
			if !strings.Contains(text, body) {
				t.Errorf("%s: rule %d lost its text in a %d-byte response", mode, i, len(text))
			}
		}
	}
}

// When not everything fits, the rules win over the recap, and whatever still
// fits after a text that does not is kept.
func TestContextHandler_RulesBeforeRecap(t *testing.T) {
	st := newTestStore(t)
	large := strings.Repeat(`a""`, 1350) // 4 KB, near the field limit; each quote is sent as two bytes
	for i := range 5 {
		saveLimits(t, st, "user_rule", fmt.Sprintf("Rule %d", i), "w", fmt.Sprintf("rule%d ", i)+large)
	}
	saveLimits(t, st, "session_summary", "Large recap", "w", "recap "+large)
	saveLimits(t, st, "task_pattern", "Small lesson", "w", "small evidence")
	text := contextText(t, st, "deep")
	for i := range 5 {
		if !strings.Contains(text, fmt.Sprintf("rule%d a", i)) {
			t.Errorf("rule %d lost its text to the recap", i)
		}
	}
	if !strings.Contains(text, "Large recap") || strings.Contains(text, "recap a") {
		t.Error("the recap that does not fit must still be listed by title")
	}
	if !strings.Contains(text, "small evidence") {
		t.Error("a text that does not fit hid a later one that does")
	}
}

func TestGetHandler_SendsTextUnescaped(t *testing.T) {
	st := newTestStore(t)
	id := saveLimits(t, st, "task_pattern", "Generics", "if a < b && c > d", "chan<- T")
	res, err := getHandler(st)(t.Context(), mcp.CallToolRequest{}, getArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if text := okText(t, res); !strings.Contains(text, "if a < b && c > d") || !strings.Contains(text, "chan<- T") {
		t.Errorf("an agent pays for escapes it has to decode: %s", text)
	}
}

// The story behind a lesson is the largest part of it. Deep sends the lesson
// and leaves the story to mem_get.
func TestContextHandler_DeepLeavesOutTheStory(t *testing.T) {
	st := newTestStore(t)
	id := saveLimits(t, st, "task_pattern", "Retry uploads", "the long story", "retry with backoff")
	text := contextText(t, st, "deep")
	if !strings.Contains(text, "retry with backoff") || strings.Contains(text, "the long story") {
		t.Errorf("deep must carry the lesson only: %s", text)
	}
	res, err := getHandler(st)(t.Context(), mcp.CallToolRequest{}, getArgs{ID: id})
	if err != nil || !strings.Contains(okText(t, res), "the long story") {
		t.Errorf("mem_get must still open the story: %v", err)
	}
}

// At the start of a task an agent picks lessons by title. Refresh re-reads the
// rules, so it does not repeat the reviews shown then.
func TestContextHandler_TitlesPickLessons(t *testing.T) {
	st := newTestStore(t)
	saveLimits(t, st, "task_pattern", "Retry uploads", "the long story", "retry with backoff")
	for i := range 3 {
		saveLimits(t, st, "user_rule", fmt.Sprintf("Upload rule %d", i), "w", fmt.Sprintf("Always retry uploads with backoff, at most %d times.", i+2))
	}
	orient, refresh := contextText(t, st, "orient"), contextText(t, st, "refresh")
	if !strings.Contains(orient, "task_pattern[1]{id,title,age_days}:") || !strings.Contains(orient, "Retry uploads") {
		t.Errorf("orient must list lessons by title only: %s", orient)
	}
	_, reviews, _ := strings.Cut(orient, "pending_reviews[")
	if n := strings.Count(reviews, "Upload rule 2"); n != 1 {
		t.Errorf("the newest rule's title is sent %d times in the reviews: %s", n, reviews)
	}
	if strings.Contains(refresh, "pending_reviews") {
		t.Errorf("refresh repeats the reviews: %s", refresh)
	}
}
