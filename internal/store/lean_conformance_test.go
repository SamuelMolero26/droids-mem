//go:build lean_conformance

package store_test

import (
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"math"
	"math/big"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --- merged from identity_lean_test.go ---

// Each case goes through a real save, so the model is compared against the
// stored fingerprint rather than a second normalizer written here.
func TestIdentity_LeanConformance(t *testing.T) {
	type claim struct{ project, kind, title, learned string }
	rule := func(title, learned string) claim { return claim{"app", "user_rule", title, learned} }
	tabs := rule("Indentation", "Use tabs not spaces")
	cases := [][2]claim{
		{tabs, tabs},
		{tabs, rule("INDENTATION!!!", "use  tabs\tnot\nspaces.")},
		{tabs, rule("Indentation", "Use spaces not tabs")},
		{tabs, rule("Indentation", "Never use tabs not spaces")},
		{tabs, rule("Indentation Use", "tabs not spaces")},
		{tabs, claim{"other", "user_rule", tabs.title, tabs.learned}},
		{tabs, claim{"app", "task_pattern", tabs.title, tabs.learned}},
		{rule("Version", "pin v1.2"), rule("Version", "pin v12")},
		{rule("Flag", "pass -x"), rule("Flag", "pass x")},
		{rule("Año", "usar ñ"), rule("Ano", "usar n")},
		{rule("Case", "ÉTÉ"), rule("Case", "été")},
		{rule("Space", "a\u00a0b"), rule("Space", "a b")},
		{rule("Feed", "a\fb"), rule("Feed", "a b")},
		{rule("Dots", "wait ... go"), rule("Dots", "wait go")},
		{rule("Quote", `say "no"`), rule("Quote", "say no")},
	}
	var args []string
	for _, tc := range cases {
		for _, c := range tc {
			args = append(args, c.project, c.kind, c.title, c.learned)
		}
	}
	want := runSearchLeanModel(t, "MemoryIdentity.lean", args)
	if len(want) != len(cases) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(cases))
	}
	for i, tc := range cases {
		s := newTestStore(t)
		var got string
		for _, c := range tc {
			res, err := s.Save(t.Context(), store.SaveRequest{
				TaskType: c.project, Kind: c.kind, Title: c.title, What: "context", Learned: c.learned,
			})
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			got = "false"
			if res.Reason == "duplicate" {
				got = "true"
			}
		}
		if got != want[i] {
			t.Errorf("%q: Go duplicate = %s, Lean = %s", tc, got, want[i])
		}
	}
}

// --- merged from judge_lean_test.go ---

func TestCandidates_LeanConformance(t *testing.T) {
	rng := rand.New(rand.NewPCG(266, 1)) //nolint:gosec // reproducible inputs
	var args, got []string
	for range 200 {
		var rows []string
		var cands []store.Scored
		for id := range rng.IntN(8) {
			// Small numbers so ties and the exact floor come up often.
			size := 1 + rng.IntN(20)
			c := store.Scored{ID: strconv.Itoa(id + 1), Inter: rng.IntN(size + 1), Size: size}
			cands = append(cands, c)
			rows = append(rows, fmt.Sprintf("%s:%d:%d:true", c.ID, c.Inter, c.Size))
		}
		rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
		args = append(args, strings.Join(rows, ";"))
		var ids []string
		for _, c := range store.SelectRelated(cands) {
			ids = append(ids, c.ID)
		}
		got = append(got, "="+strings.Join(ids, ","))
	}
	want := runSearchLeanModel(t, "Candidates.lean", args)
	if len(want) != len(args) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(args))
	}
	for i := range args {
		if got[i] != want[i] {
			t.Errorf("%q: Go = %s, Lean = %s", args[i], got[i], want[i])
		}
	}
}

func TestJudge_LeanConformance(t *testing.T) {
	var args, got []string
	for _, state := range []string{"pending", "compatible", "conflicts"} {
		for _, verdict := range []string{"compatible", "conflicts", "supersedes", "unsure"} {
			for _, confirmed := range []bool{true, false} {
				ctx := t.Context()
				s := newTestStore(t)
				newID, oldID := pair(t, s)
				req := store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: state}
				if state != "pending" {
					if _, err := s.Judge(ctx, req); err != nil {
						t.Fatal(err)
					}
				}
				req.Verdict, req.Confirmed = verdict, confirmed
				res, err := s.Judge(ctx, req)
				out := "rejected"
				if err == nil {
					out = res.State
				} else {
					mustValidationError(t, err)
				}
				old, gerr := s.GetRow(ctx, oldID)
				if gerr != nil || (old == nil) != (out == "retired") {
					t.Fatalf("%s,%s,%t: outcome %s but predecessor = %v, %v", state, verdict, confirmed, out, old, gerr)
				}
				args = append(args, fmt.Sprintf("%s,%s,%t", state, verdict, confirmed))
				got = append(got, out)
			}
		}
	}
	want := runSearchLeanModel(t, "Judgment.lean", args)
	if len(want) != len(args) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(args))
	}
	for i := range args {
		if got[i] != want[i] {
			t.Errorf("%s: Go = %s, Lean = %s", args[i], got[i], want[i])
		}
	}
}

// --- merged from project_lean_test.go ---

// Compare actual reads and transactional replacements, not a second
// implementation of the policy in Go. IDs 1 and 2 map to the Lean fixture.
func TestProject_LeanIsolation(t *testing.T) {
	projects := map[int]string{10: "my.repo", 20: "myrepo"}
	type scenario struct {
		access string
		bound  string
		claim  int
		target int
	}
	var cases []scenario
	var args []string
	for _, a := range []struct{ access, bound string }{
		{"missing", ""}, {"ambiguous", ""}, {"discovery", ""}, {"10", projects[10]}, {"20", projects[20]},
	} {
		for _, claim := range []int{10, 20} {
			for _, target := range []int{1, 2} {
				cases = append(cases, scenario{a.access, a.bound, claim, target})
				args = append(args, fmt.Sprintf("%s,%d,%d", a.access, claim, target))
			}
		}
	}
	want := runSearchLeanModel(t, "ProjectIsolation.lean", args)
	if len(want) != len(cases) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(cases))
	}
	for i, tc := range cases {
		t.Run(args[i], func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			var ids [3]string
			for id := 1; id <= 2; id++ {
				req := userRule("Database policy", "Use PostgreSQL")
				req.TaskType = projects[id*10]
				r, err := s.Save(ctx, req)
				if err != nil || r.Status != "saved" {
					t.Fatalf("seed %d: %+v, %v", id, r, err)
				}
				ids[id] = r.ID
			}
			agent := s.ForProject(tc.bound)
			target := ids[tc.target]
			results, err := agent.Search(ctx, store.SearchRequest{
				Query: "PostgreSQL", AllProjects: tc.access == "discovery",
			})
			if err != nil && tc.access != "ambiguous" && tc.access != "missing" {
				t.Fatal(err)
			}
			visible := results != nil && containsID(results.Results, target)
			req := userRule("Replacement engine", "Install SQLite instead")
			req.TaskType, req.Supersedes = projects[tc.claim], target
			res, err := agent.Save(ctx, req)
			accepted := err == nil
			if err != nil {
				mustValidationError(t, err)
			}
			if got := fmt.Sprintf("%t,%t", visible, accepted); got != want[i] {
				t.Errorf("Go read,commit = %s, Lean isolation = %s", got, want[i])
			}
			if accepted && (res.Status != "saved" || res.Superseded != target) {
				t.Fatalf("incomplete replacement: %+v", res)
			}
			for _, id := range ids[1:] {
				m, err := s.GetRow(ctx, id)
				if err != nil || (m == nil) != (accepted && id == target) {
					t.Fatalf("unexpected effect on %s: %+v, %v", id, m, err)
				}
			}
			if counts, err := s.Counts(ctx); err != nil || counts.Total != 2 {
				t.Fatalf("partial transaction: %+v, %v", counts, err)
			}
		})
	}
}

// --- merged from search_lean_test.go ---

// Run with the pinned Lean toolchain on PATH:
// go test -tags lean_conformance -run '^TestSearch_Lean' ./internal/store
func TestSearch_LeanPagination(t *testing.T) {
	limits := []int{math.MinInt, 1000, math.MaxInt}
	for limit := -3; limit <= 25; limit++ {
		limits = append(limits, limit)
	}
	args := make([]string, 0, len(limits))
	for _, limit := range limits {
		args = append(args, strconv.Itoa(limit))
	}
	sizes := runSearchLeanModel(t, "SearchLimit.lean", args)
	if len(sizes) != len(limits) {
		t.Fatalf("Lean returned %d sizes, want %d: %q", len(sizes), len(limits), sizes)
	}

	s := seedPaginationCorpus(t)
	for i, limit := range limits {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			wantSize, err := strconv.Atoi(sizes[i])
			if err != nil {
				t.Fatalf("parse Lean result %q: %v", sizes[i], err)
			}
			assertSearchPage(t, s, "pagination", limit, paginationMatches, wantSize)
		})
	}
}

func TestSearch_LeanReranking(t *testing.T) {
	// Dyadic fractions at this scale let us compare exactly and probe both
	// sides of a tie without modeling arbitrary float64 rounding in Lean.
	const units int64 = 1 << 50
	cases := []struct {
		name          string
		bm25, overlap int64
	}{
		{"no overlap", -3 * units / 2, 0},
		{"full overlap", -units, units},
		{"tie", -5 * units / 4, units / 4},
		{"just above tie", -5 * units / 4, units/4 - 1},
		{"just below tie", -5 * units / 4, units/4 + 1},
	}
	args := make([]string, 0, len(cases))
	for _, tc := range cases {
		args = append(args, strconv.FormatInt(tc.bm25, 10)+","+strconv.FormatInt(tc.overlap, 10))
	}
	scores := runSearchLeanModel(t, "SearchRanking.lean", args)
	if len(scores) != len(cases) {
		t.Fatalf("Lean returned %d scores, want %d: %q", len(scores), len(cases), scores)
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := strconv.ParseInt(scores[i], 10, 64)
			if err != nil {
				t.Fatalf("parse Lean score %q: %v", scores[i], err)
			}
			got := store.CompositeScore(store.SearchResult{
				Score:        float64(tc.bm25) / float64(units),
				OverlapScore: float64(tc.overlap) / float64(units),
			})
			if wantScore := float64(want) / float64(units); got != wantScore {
				t.Errorf("Go score %.17g, want Lean score %.17g", got, wantScore)
			}
		})
	}
}

func TestSearch_LeanMetrics(t *testing.T) {
	report := evalMetricsFixture(t)
	args := make([]string, 0, len(report.Pairs))
	for _, row := range report.Pairs {
		if row.Resolution == "ok" {
			args = append(args, strconv.Itoa(row.SearchRank))
		} else {
			args = append(args, "excluded")
		}
	}
	got := report.MemSearch
	scores := runSearchLeanModel(t, "SearchMetrics.lean", args)
	if len(scores) != 5 || scores[0] != strconv.Itoa(got.Scored) {
		t.Fatalf("Lean metrics = %q, want five values and scored count %d", scores, got.Scored)
	}
	for i, metric := range []struct {
		name string
		got  float64
	}{
		{"Recall@1", got.RecallAt1},
		{"Recall@5", got.RecallAt5},
		{"Recall@10", got.RecallAt10},
		{"MRR", got.MRR},
	} {
		exact, ok := new(big.Rat).SetString(scores[i+1])
		if !ok {
			t.Fatalf("parse Lean %s: %q", metric.name, scores[i+1])
		}
		want, _ := exact.Float64()
		if math.IsNaN(metric.got) || math.Abs(metric.got-want) > 1e-12 {
			t.Errorf("%s = %g, want Lean %s", metric.name, metric.got, exact.RatString())
		}
	}
}

// The default call (no limit) is scored by the same model as the window-20
// diagnostic, over the same fixtures.
func TestSearch_LeanDefaultMetrics(t *testing.T) {
	report := evalMetricsFixture(t)
	// The fixture must distinguish the default page from the window-20
	// diagnostic, or Lean would validate ranks from the wrong call.
	distinguishes := false
	for _, row := range report.Pairs {
		if row.Resolution == "ok" && row.SearchRank > 5 && row.DefaultRank == 0 {
			distinguishes = true
		}
	}
	if !distinguishes {
		t.Fatalf("fixture no longer distinguishes default ranks from window-20 ranks: %+v", report.Pairs)
	}
	args := make([]string, 0, len(report.Pairs))
	for _, row := range report.Pairs {
		if row.Resolution == "ok" {
			args = append(args, strconv.Itoa(row.DefaultRank))
		} else {
			args = append(args, "excluded")
		}
	}
	got := report.MemSearch
	scores := runSearchLeanModel(t, "SearchMetrics.lean", args)
	if len(scores) != 5 || scores[0] != strconv.Itoa(got.Scored) {
		t.Fatalf("Lean metrics = %q, want five values and scored count %d", scores, got.Scored)
	}
	for i, metric := range []struct {
		name string
		got  float64
	}{
		{"default Recall@1", got.DefaultRecallAt1},
		{"default Recall@5", got.DefaultRecallAt5},
		{"default MRR", got.DefaultMRR},
	} {
		idx := []int{1, 2, 4}[i]
		exact, ok := new(big.Rat).SetString(scores[idx])
		if !ok {
			t.Fatalf("parse Lean %s: %q", metric.name, scores[idx])
		}
		want, _ := exact.Float64()
		if math.IsNaN(metric.got) || math.Abs(metric.got-want) > 1e-12 {
			t.Errorf("%s = %g, want Lean %s", metric.name, metric.got, exact.RatString())
		}
	}
}

func TestSearch_LeanPreview(t *testing.T) {
	var args []string
	lengths := []int{0, 1, 499, 500, 501, 502, 1000}
	for _, n := range lengths {
		args = append(args, strconv.Itoa(n))
	}
	want := runSearchLeanModel(t, "LearnedPreview.lean", args)
	if len(want) != len(lengths) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(lengths))
	}
	for i, n := range lengths {
		for _, char := range []string{"a", "é", "日", "🙂"} {
			var shown, total int
			if _, err := fmt.Sscanf(want[i], "%d:%d", &shown, &total); err != nil {
				t.Fatal(err)
			}
			expected := strings.Repeat(char, shown)
			if total > 0 {
				expected += fmt.Sprintf("... (%d chars total)", total)
			}
			if got := store.LearnedPreview(strings.Repeat(char, n)); got != expected {
				t.Errorf("%d x %q: Go preview differs, Lean = %s", n, char, want[i])
			}
		}
	}
}

// The omitted count is read from the rendered text, because that is all an
// agent sees.
func TestContext_LeanRules(t *testing.T) {
	s := newTestStore(t)
	var args, got []string
	for total := range 21 {
		if total > 0 {
			if _, err := s.Save(t.Context(), userRule(fmt.Sprintf("Policy %02d", total), fmt.Sprintf("Owners%02d review module%02d", total, total))); err != nil {
				t.Fatal(err)
			}
		}
		for _, mode := range []store.ContextMode{store.ModeOrient, store.ModeDeep, store.ModeRefresh} {
			resp, err := s.Context(t.Context(), store.ContextRequest{TaskType: "go_style", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Reason != "" {
				t.Errorf("%s with %d rules: reason = %q, but the budget was not reached", mode, total, resp.Reason)
			}
			omitted := 0
			if _, line, ok := strings.Cut(store.RenderContext("sess_1", resp, time.Now()), "\nomitted: "); ok {
				if _, err := fmt.Sscanf(line, "%d user_rule", &omitted); err != nil {
					t.Fatalf("omitted line %q: %v", line, err)
				}
			}
			args = append(args, fmt.Sprintf("%s:%d", mode, total))
			got = append(got, fmt.Sprintf("%d:%d:%d", len(resp.UserRules), len(resp.Browse), omitted))
		}
	}
	want := runSearchLeanModel(t, "ContextRules.lean", args)
	if len(want) != len(args) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(args))
	}
	for i := range args {
		if got[i] != want[i] {
			t.Errorf("%s rules: Go = %s, Lean = %s", args[i], got[i], want[i])
		}
	}
}

// Random projects around the limit, with few sessions and many equal times, so
// every deletion rule decides something.
func TestRetention_LeanRecaps(t *testing.T) {
	rng := rand.New(rand.NewPCG(231, 16)) // #nosec G404 -- reproducible test data
	var args, got []string
	for c := range 24 {
		s, db := newTestStoreWithConn(t)
		rows := make([]recapRow, 28+rng.IntN(18))
		model := make([]string, len(rows))
		for i := range rows {
			session := rng.IntN([]int{2, 12, 60}[c%3])
			rows[i] = recapRow{id: fmt.Sprintf("r%02d", i), session: fmt.Sprintf("s%d", session),
				at: int64(1 + rng.IntN(len(rows)/2)), pinned: rng.IntN(10) == 0}
			pinned := 0
			if rows[i].pinned {
				pinned = 1
			}
			model[i] = fmt.Sprintf("%d:%d:%d:%d", i, session, rows[i].at, pinned)
		}
		seedRecaps(t, db, rows)
		saved := mustSave(t, s, recap("the newest")).ID
		rows = append(rows, recapRow{id: saved})
		var kept []string
		for i, r := range rows {
			if rowExists(t, db, r.id) {
				kept = append(kept, strconv.Itoa(i))
			}
		}
		args = append(args, strings.Join(append(model, fmt.Sprintf("%d:999:999:0", len(model))), ","))
		got = append(got, strings.Join(kept, ","))
	}
	want := runSearchLeanModel(t, "Retention.lean", args)
	if len(want) != len(got) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(got))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("recaps kept: Go = %s, Lean = %s", got[i], want[i])
		}
	}
}

func runSearchLeanModel(t *testing.T, model string, args []string) []string {
	t.Helper()
	path := filepath.Join("..", "..", "formal", "lean", model)
	out, err := exec.CommandContext(t.Context(), "lean", append([]string{"--run", path}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("Lean proof/model %s: %v\n%s", model, err, out)
	}
	return strings.Fields(string(out))
}
