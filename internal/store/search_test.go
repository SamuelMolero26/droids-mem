package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// --- merged from search_test.go ---

func seedMemories(t *testing.T, s *store.Store) {
	t.Helper()
	memories := []store.SaveRequest{
		{
			TaskType: "crm_upload",
			Kind:     "error_resolution",
			Title:    "HubSpot phone field mapping",
			What:     "Upload failed because target field was phone_number",
			Learned:  "Map Phone Number to phone",
			Tags:     "hubspot phone field-mapping",
		},
		{
			TaskType: "crm_upload",
			Kind:     "task_pattern",
			Title:    "CSV date normalization",
			What:     "Import fails when dates are not ISO-8601",
			Learned:  "Normalize all dates to ISO-8601 before upload",
			Tags:     "csv dates iso8601",
		},
		{
			TaskType: "crm_upload",
			Kind:     "user_rule",
			Title:    "Company name abbreviation",
			What:     "User corrected company field format",
			Learned:  "Always abbreviate Company as Co.",
			Tags:     "company abbreviation format",
		},
		{
			TaskType: "email_sync",
			Kind:     "error_resolution",
			Title:    "SMTP auth failure",
			What:     "Email sync failed with 535 auth error",
			Learned:  "Use app password not account password for SMTP",
			Tags:     "smtp auth email password",
		},
	}
	for _, m := range memories {
		if _, err := s.Save(context.Background(), m); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

const paginationMatches = 25

func seedPaginationCorpus(t *testing.T) *store.Store {
	t.Helper()
	s, conn := newTestStoreWithConn(t)
	// Seed distinct rows directly so Save's deduplication cannot shrink the
	// corpus below the page boundary. The real FTS insert trigger runs.
	for _, group := range []struct {
		taskType string
		title    string
		count    int
	}{
		{"pagination", "quartz", paginationMatches},
		{"other", "quartz", 3},
		{"pagination", "granite", 1},
	} {
		for i := range group.count {
			id := fmt.Sprintf("mem_%s_%s_%d", group.taskType, group.title, i)
			if _, err := conn.ExecContext(t.Context(), `
				INSERT INTO memories
					(id, session_id, task_type, kind, title, what, learned, tags, fingerprint, created_at, updated_at)
				VALUES (?, 'sess_pagination', ?, 'task_pattern', ?, 'context', 'lesson', '', ?, 1, 1)
			`, id, group.taskType, group.title, id); err != nil {
				t.Fatalf("insert pagination row %q: %v", id, err)
			}
		}
	}
	return s
}

func assertSearchPage(t *testing.T, s *store.Store, taskType string, limit, wantTotal, wantSize int) {
	t.Helper()
	got, err := s.Search(t.Context(), store.SearchRequest{Query: "quartz", TaskType: taskType, Limit: limit})
	if err != nil {
		t.Fatalf("Search(%q, limit=%d): %v", taskType, limit, err)
	}
	if got.Total != wantTotal || len(got.Results) != wantSize {
		t.Fatalf("Search(%q, limit=%d) total/page size = %d/%d, want %d/%d",
			taskType, limit, got.Total, len(got.Results), wantTotal, wantSize)
	}
	wantIDs := make(map[string]bool, wantTotal)
	for i := range wantTotal {
		wantIDs[fmt.Sprintf("mem_%s_quartz_%d", taskType, i)] = true
	}
	for _, row := range got.Results {
		if row.TaskType != taskType || row.Title != "quartz" {
			t.Errorf("result %q: task type/title = %q/%q, want %q/quartz", row.ID, row.TaskType, row.Title, taskType)
		}
		if !wantIDs[row.ID] {
			t.Errorf("unexpected or duplicate result ID %q in project %q", row.ID, taskType)
		}
		delete(wantIDs, row.ID)
	}
}

func TestSearch_Pagination(t *testing.T) {
	s := seedPaginationCorpus(t)
	for _, tc := range []struct {
		name, taskType             string
		limit, wantTotal, wantSize int
	}{
		{"negative defaults", "pagination", -1, paginationMatches, 5},
		{"zero defaults", "pagination", 0, paginationMatches, 5},
		{"one", "pagination", 1, paginationMatches, 1},
		{"explicit limit", "pagination", 7, paginationMatches, 7},
		{"below maximum", "pagination", 19, paginationMatches, 19},
		{"at maximum", "pagination", 20, paginationMatches, 20},
		{"above maximum", "pagination", 21, paginationMatches, 20},
		{"largest integer", "pagination", math.MaxInt, paginationMatches, 20},
		{"fewer matches than limit", "other", 20, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertSearchPage(t, s, tc.taskType, tc.limit, tc.wantTotal, tc.wantSize)
		})
	}
	t.Run("all projects overrides task type", func(t *testing.T) {
		got, err := s.Search(t.Context(), store.SearchRequest{
			Query: "quartz", TaskType: "other", AllProjects: true, Limit: 20,
		})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if got.Total != paginationMatches+3 || len(got.Results) != 20 {
			t.Fatalf("all-project total/page size = %d/%d, want %d/20", got.Total, len(got.Results), paginationMatches+3)
		}
	})
}

// Save stores task_type trimmed and lowercased, so the search filter must apply
// the same policy or a caller reusing its own spelling silently loses recall.
func TestSearch_FilterByTaskType_NormalizesSpelling(t *testing.T) {
	s := newTestStore(t)
	seedMemories(t, s)

	for _, tt := range []string{"email_sync", "Email_Sync", "  email_sync  "} {
		resp, err := s.Search(context.Background(), store.SearchRequest{Query: "auth", TaskType: tt})
		if err != nil {
			t.Fatalf("Search(%q): %v", tt, err)
		}
		if len(resp.Results) == 0 {
			t.Fatalf("Search(%q): want results, got none", tt)
		}
		for _, r := range resp.Results {
			if r.TaskType != "email_sync" {
				t.Errorf("Search(%q): want task_type email_sync, got %q", tt, r.TaskType)
			}
		}
	}
}

func TestSearch_FilterByKind(t *testing.T) {
	s := newTestStore(t)
	seedMemories(t, s)

	resp, err := s.Search(context.Background(), store.SearchRequest{Query: "upload mapping dates", Kind: "task_pattern"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, r := range resp.Results {
		if r.Kind != "task_pattern" {
			t.Errorf("expected kind task_pattern, got %q", r.Kind)
		}
	}
}

func TestSearch_NoResults_ReturnsEmptySlice(t *testing.T) {
	s := newTestStore(t)
	seedMemories(t, s)

	resp, err := s.Search(context.Background(), store.SearchRequest{Query: "xyznonexistentterm"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Results == nil {
		t.Error("expected empty slice, got nil")
	}
	if len(resp.Results) != 0 {
		t.Errorf("expected 0 results, got %d", len(resp.Results))
	}
}

func TestSearch_ResultsOrderedByComposite(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	// All four rows have the same token count. Only the title match has
	// literal overlap in the fields Go considers (title and learned).
	rawFirst := saveSearchRow(t, s, "Bulk import", "mapping mapping mapping mapping mapping", "Inspect queue")
	rawSecond := saveSearchRow(t, s, "Upload jobs", "mapping mapping mapping mapping report", "Log failures")
	promoted := saveSearchRow(t, s, "Mapping", "Use a reviewed process to normalize", "Transform records")
	unweightedThird := saveSearchRow(t, s, "Review fields", "mapping mapping report cache adapter", "Read output")
	const query = "mapping"

	raw := rawSearchRanks(t, conn, query)
	wantWeighted := []string{rawFirst, rawSecond, promoted, unweightedThird}
	if len(raw) != len(wantWeighted) {
		t.Fatalf("raw BM25 matched %d rows, want %d", len(raw), len(wantWeighted))
	}
	for i, row := range raw {
		if row.id != wantWeighted[i] || i > 0 && !(raw[i-1].weighted < row.weighted) {
			t.Fatalf("fixture must have strict weighted order %v, got %+v", wantWeighted, raw)
		}
		if row.id != promoted && !(row.unweighted < raw[2].unweighted) {
			t.Fatalf("fixture's promoted row must rank last without weights, got %+v", raw)
		}
	}

	for _, tc := range []struct {
		name     string
		wantRank []rawSearchRank
	}{
		{"weighted candidate window", []rawSearchRank{raw[2]}},
		{"reverses weighted order", []rawSearchRank{raw[2], raw[0]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Search(t.Context(), store.SearchRequest{Query: query, Limit: len(tc.wantRank)})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if got.Total != len(raw) || len(got.Results) != len(tc.wantRank) {
				t.Fatalf("Search total/page size = %d/%d, want %d/%d",
					got.Total, len(got.Results), len(raw), len(tc.wantRank))
			}
			for i, want := range tc.wantRank {
				row := got.Results[i]
				if row.ID != want.id || row.Score != want.weighted {
					t.Errorf("result %d ID/weighted score = %q/%g, want %q/%g",
						i, row.ID, row.Score, want.id, want.weighted)
				}
			}
		})
	}
}

type rawSearchRank struct {
	id                   string
	weighted, unweighted float64
}

func rawSearchRanks(t *testing.T, conn *sql.DB, match string) []rawSearchRank {
	t.Helper()
	rows, err := conn.QueryContext(t.Context(), `
		SELECT m.id, bm25(memories_fts, 3, 1, 2, 1) AS weighted, bm25(memories_fts)
		FROM memories_fts JOIN memories m ON m.rowid = memories_fts.rowid
		WHERE memories_fts MATCH ?
		ORDER BY weighted
	`, match)
	if err != nil {
		t.Fatalf("query raw BM25: %v", err)
	}
	defer rows.Close()

	ranks := []rawSearchRank{}
	for rows.Next() {
		var row rawSearchRank
		if err := rows.Scan(&row.id, &row.weighted, &row.unweighted); err != nil {
			t.Fatalf("scan raw BM25: %v", err)
		}
		ranks = append(ranks, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read raw BM25: %v", err)
	}
	return ranks
}

// TestCompositeScore_OverlapPromotesLowBM25 proves the re-rank is not a no-op:
// a result with a weaker BM25 rank but full token overlap must outrank a
// stronger-BM25 result with zero overlap. Under the old "BM25 primary, overlap
// only as tiebreaker" sort this promotion never happened.
//
// The 0.5 BM25 gap is deliberate: a full-overlap result earns exactly
// overlapWeight, so the gap must stay below it for the promotion to be
// possible at all. Picking a gap equal to the weight (as this test originally
// did, at 1.0) asserts a tie, not a promotion. If overlapWeight is ever tuned
// below 0.5 this fails — correctly, because at that point the blend can no
// longer overturn even a marginal BM25 difference.
func TestCompositeScore_OverlapPromotesLowBM25(t *testing.T) {
	weakBM25HighOverlap := store.SearchResult{Score: -1.0, OverlapScore: 1.0} // composite -1.0 - overlapWeight
	strongBM25NoOverlap := store.SearchResult{Score: -1.5, OverlapScore: 0.0} // composite -1.5

	if store.CompositeScore(weakBM25HighOverlap) >= store.CompositeScore(strongBM25NoOverlap) {
		t.Fatalf("high-overlap result did not outrank stronger-BM25 result: %f vs %f",
			store.CompositeScore(weakBM25HighOverlap), store.CompositeScore(strongBM25NoOverlap))
	}
}

// FTS5 must stem text and treat input punctuation and keywords as literal text,
// not as MATCH syntax. Check IDs so partial matches and wildcards cannot slip by.
func TestSearch_FTS5SpecialChars(t *testing.T) {
	s := newTestStore(t)
	phone := saveSearchRow(t, s, "Phone routing", "Normalize imports", "Route contact numbers")
	mapping := saveSearchRow(t, s, "Vendor imports", "Normalize account codes", "Map supplier references")
	saveSearchRow(t, s, "Phonebook export", "Records contact names", "Choose a comma separator")
	not := saveSearchRow(t, s, "Retry budget", "Report exhausted attempts", "Do not retry indefinitely")

	both := []string{phone, mapping}
	for _, tc := range []struct {
		name, query string
		wantIDs     []string
	}{
		{"porter stemming", "mapping", []string{mapping}},
		{"comma", "phone, mapping", both},
		{"column syntax", "phone: mapping", both},
		{"parentheses", "(phone) mapping", both},
		{"or keyword", "phone OR mapping", both},
		{"not keyword", "phone NOT mapping", []string{phone, not, mapping}},
		{"near keyword", "phone NEAR mapping", both},
		{"caret and digit", "phone^2 mapping", []string{mapping}},
		{"literal wildcard", "phone* mapping", both},
		{"unbalanced quote", `phone "mapping`, both},
		{"leading hyphen", "-phone mapping", []string{mapping}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Search(t.Context(), store.SearchRequest{Query: tc.query})
			if err != nil {
				t.Fatalf("Search(%q): %v", tc.query, err)
			}
			gotIDs := make([]string, 0, len(got.Results))
			for _, row := range got.Results {
				gotIDs = append(gotIDs, row.ID)
			}
			slices.Sort(gotIDs)
			wantIDs := slices.Clone(tc.wantIDs)
			slices.Sort(wantIDs)
			if got.Total != len(wantIDs) || !slices.Equal(gotIDs, wantIDs) {
				t.Errorf("Search(%q) total/IDs = %d/%q, want %d/%q", tc.query, got.Total, gotIDs, len(wantIDs), wantIDs)
			}
		})
	}
}

func saveSearchRow(t *testing.T, s *store.Store, title, what, learned string) string {
	t.Helper()
	got, err := s.Save(t.Context(), store.SaveRequest{
		TaskType: "search", Kind: "task_pattern", Title: title, What: what, Learned: learned,
	})
	if err != nil {
		t.Fatalf("save search fixture %q: %v", title, err)
	}
	if got.Status != "saved" || got.ID == "" {
		t.Fatalf("save search fixture %q: status = %q, ID = %q", title, got.Status, got.ID)
	}
	return got.ID
}

// TestSearch_OnlyPunctuation returns a definitive empty (no tokens) rather than
// crashing on an empty MATCH expression. The gate returns zero SQL, total 0,
// and the no_searchable_text message so agents stop re-querying to verify.
func TestSearch_OnlyPunctuation(t *testing.T) {
	s := newTestStore(t)
	seedMemories(t, s)

	resp, err := s.Search(context.Background(), store.SearchRequest{Query: ",,, ::: ()"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Results == nil {
		t.Error("expected empty slice, got nil")
	}
	if len(resp.Results) != 0 {
		t.Errorf("expected 0 results, got %d", len(resp.Results))
	}
	if resp.Total != 0 {
		t.Errorf("expected total 0, got %d", resp.Total)
	}
	const wantMessage = "query contains no searchable text (no letters or digits); nothing can match"
	if resp.Message != wantMessage {
		t.Errorf("message = %q, want %q", resp.Message, wantMessage)
	}
}

// TestSearch_KeepsFullLearned is the session-relevance regression lock:
// Store.Search must keep returning full rows (the hook/session pull injects
// full Learned into the prompt). Only the CLI/MCP boundary projects to
// compact — a long learned must arrive here uncut.
func TestSearch_KeepsFullLearned(t *testing.T) {
	s := newTestStore(t)
	// Note: save trims trailing whitespace, so build the fixture without any.
	full := strings.TrimSpace(strings.Repeat("critical detail ", 100)) // ~1599 runes
	if _, err := s.Save(context.Background(), store.SaveRequest{
		TaskType: "relevance_full", Kind: "task_pattern",
		Title: "Full learned regression", What: "hook injects this", Learned: full, Tags: "regression",
	}); err != nil {
		t.Fatalf("seed save: %v", err)
	}

	resp, err := s.Search(context.Background(), store.SearchRequest{Query: "regression hook injects", TaskType: "relevance_full"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(resp.Results))
	}
	if resp.Results[0].Learned != full {
		t.Errorf("Learned cut to %d runes, want full %d", len([]rune(resp.Results[0].Learned)), len([]rune(full)))
	}
}

func TestSearch_Validation_EmptyQuery(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Search(context.Background(), store.SearchRequest{Query: ""})
	if err == nil {
		t.Error("expected validation error for empty query")
	}
}

func TestSearch_Validation_InvalidKind(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Search(context.Background(), store.SearchRequest{Query: "phone", Kind: "bad_kind"})
	if err == nil {
		t.Error("expected validation error for invalid kind")
	}
}

// --- merged from search_compact_test.go ---

// TestLearnedPreview locks the compact-row truncation contract: short input
// passes through with no marker, long input is cut at a rune (not byte)
// boundary with a suffix naming the total rune count.
func TestLearnedPreview(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "exactly at cap has no marker",
			input: strings.Repeat("a", store.LearnedPreviewMaxRunes),
			want:  strings.Repeat("a", store.LearnedPreviewMaxRunes),
		},
		{
			name:  "unicode truncates at rune boundary with rune count",
			input: strings.Repeat("日", 600),
			want:  strings.Repeat("日", store.LearnedPreviewMaxRunes) + "... (600 chars total)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := store.LearnedPreview(tt.input)
			if got != tt.want {
				t.Errorf("LearnedPreview = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("LearnedPreview is not valid UTF-8: %q", got)
			}
		})
	}
}

// TestToCompactSearchResponse is the single proof for the shared list
// projection: allow-listed keys only, preview
// applied, total/message passed through, help only when results exist.
func TestToCompactSearchResponse(t *testing.T) {
	resp := &store.SearchResponse{
		Results: []store.SearchResult{
			{
				ID: "mem_01", Kind: "task_pattern", Title: "T", Learned: "short lesson",
				TaskType: "proj", CreatedAt: 123, AuthoredAt: 99, Score: -1.5, OverlapScore: 0.9,
				ExpandCount: 3, LastExpandedAt: 456,
			},
			{
				ID: "mem_02", Kind: "task_pattern", Title: "P", Learned: "x",
				TaskType: "proj",
			},
		},
		Total:   2,
		Message: "some message",
	}

	got := store.ToCompactSearchResponse(resp, "expand me")
	if got.Total != 2 || got.Message != "some message" {
		t.Fatalf("total/message not passed through: %+v", got)
	}
	if len(got.Help) != 1 || got.Help[0] != "expand me" {
		t.Fatalf("help = %v, want the boundary's text when results exist", got.Help)
	}
	if empty := store.ToCompactSearchResponse(&store.SearchResponse{}, "expand me"); len(empty.Help) != 0 {
		t.Fatalf("empty response help = %v, want none", empty.Help)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("payload not JSON: %v", err)
	}
	if len(decoded.Results) != 2 {
		t.Fatalf("want 2 rows, got %d", len(decoded.Results))
	}
	byID := map[string]map[string]any{}
	for _, r := range decoded.Results {
		byID[r["id"].(string)] = r
	}
	for _, want := range []string{"id", "kind", "title", "task_type", "learned_preview", "authored_at"} {
		if _, ok := byID["mem_01"][want]; !ok {
			t.Errorf("compact row missing %q: %v", want, byID["mem_01"])
		}
	}
	for _, dropped := range []string{"learned", "score", "overlap_score", "expand_count", "created_at", "last_expanded_at", "pinned", "needs_review", "review_after"} {
		if _, ok := byID["mem_01"][dropped]; ok {
			t.Errorf("compact row leaks %q: %v", dropped, byID["mem_01"])
		}
	}
	if byID["mem_01"]["learned_preview"] != "short lesson" {
		t.Errorf("preview not applied: %v", byID["mem_01"]["learned_preview"])
	}
}

// --- merged from search_window_test.go ---

// Sixteen same-topic distractors push a long-bodied target past the default
// 15-candidate window; limit 20 (60 candidates) still reaches it. Records the
// window difference as a measured miss, not a ranking defect.
func TestSearch_DefaultWindowMissesTargetBehindSameTopicGroup(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	words := strings.FieldsSeq("amber basalt cobalt dune ember fjord garnet harbor indigo jasper kelp lagoon marble nickel onyx pewter")
	for w := range words {
		resp, err := s.Save(ctx, store.SaveRequest{TaskType: "window", Kind: "task_pattern",
			Title: "Widget " + w, What: "short " + w + " note", Learned: "widget " + w + " detail"})
		if err != nil || resp.Status != "saved" {
			t.Fatalf("seed %q: %v %v", w, resp, err)
		}
	}
	filler := strings.Repeat("unrelated planning text ", 80)
	target, err := s.Save(ctx, store.SaveRequest{TaskType: "window", Kind: "task_pattern",
		Title: "Widget guide", What: filler, Learned: "widget " + filler})
	if err != nil || target.Status != "saved" {
		t.Fatalf("seed target: %v %v", target, err)
	}

	found := func(limit int) int {
		resp, err := s.Search(ctx, store.SearchRequest{Query: "widget", TaskType: "window", Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range resp.Results {
			if r.ID == target.ID {
				return i + 1
			}
		}
		return 0
	}
	if def, wide := found(0), found(20); def != 0 || wide == 0 {
		t.Fatalf("default rank = %d, limit-20 rank = %d; want miss then hit", def, wide)
	} else {
		t.Logf("17 same-topic rows: default call misses, limit 20 ranks target at %d", wide)
	}
}
