package store_test

import (
	"context"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"math"
	"testing"
)

// --- merged from eval_metrics_test.go ---

func evalMetricsFixture(t *testing.T) *store.EvalReport {
	t.Helper()
	s := newTestStore(t)

	// Four title matches outrank the one "basalt" match found only in What.
	// The two identical chart titles live in different projects to avoid dedupe.
	// Nine "cedar hemlock" title matches place the What-only targets at 10 and 11.
	for _, row := range []struct {
		project, title, what string
	}{
		{"metrics", "Basalt compass", "Calibrate the needle"},
		{"metrics", "Basalt saddle", "Adjust the strap"},
		{"metrics", "Basalt chart", "Mark the contours"},
		{"charts", "Basalt chart", "Update the legend"},
		{"metrics", "Orchard ledger", "Basalt"},
		{"metrics", "Cedar hemlock beacon", "Inspect the lamp"},
		{"metrics", "Cedar hemlock gauge", "Calibrate the dial"},
		{"metrics", "Cedar hemlock spindle", "Check the thread"},
		{"metrics", "Cedar hemlock roster", "Verify the names"},
		{"metrics", "Cedar hemlock valve", "Open the drain"},
		{"metrics", "Cedar hemlock pulley", "Tighten the belt"},
		{"metrics", "Cedar hemlock marker", "Replace the cap"},
		{"metrics", "Cedar hemlock stamp", "Refill the ink"},
		{"metrics", "Cedar hemlock cradle", "Measure the depth"},
		{"metrics", "Hemlock signal", "Cedar"},
		{"metrics", "Clay semaphore", "Hemlock"},
	} {
		resp, err := s.Save(t.Context(), store.SaveRequest{
			TaskType: row.project,
			Kind:     "task_pattern",
			Title:    row.title,
			What:     row.what,
			Learned:  "Keep a record",
		})
		if err != nil {
			t.Fatalf("save %q in %q: %v", row.title, row.project, err)
		}
		if resp.Status != "saved" {
			t.Fatalf("save %q in %q: status = %q, want saved", row.title, row.project, resp.Status)
		}
	}

	report, err := s.Eval(t.Context(), []store.Fixture{
		{Query: "compass", ExpectTitle: "Basalt compass"},
		{Query: "basalt", ExpectTitle: "Orchard ledger"},
		{Query: "cedar", ExpectTitle: "Hemlock signal"},
		{Query: "hemlock", ExpectTitle: "Clay semaphore"},
		{Query: "glacier", ExpectTitle: "Basalt compass"},   // Valid title, no FTS match.
		{Query: "compass", ExpectTitle: "Missing registry"}, // FTS match, no such title.
		{Query: "chart", ExpectTitle: "Basalt chart"},
	})
	if err != nil {
		t.Fatalf("Eval search metrics fixture: %v", err)
	}
	return report
}

func TestEval_SearchMetrics(t *testing.T) {
	report := evalMetricsFixture(t)
	wantPairs := []struct {
		name, resolution  string
		rank, defaultRank int
	}{
		{"rank-one", "ok", 1, 1},
		{"rank-five", "ok", 5, 5},
		{"rank-ten", "ok", 10, 0},
		{"rank-eleven", "ok", 11, 0},
		{"resolved-miss", "ok", 0, 0},
		{"unresolved", "unresolved", 0, 0},
		{"ambiguous", "ambiguous", 0, 0},
	}
	if got := len(report.Pairs); got != len(wantPairs) {
		t.Fatalf("len(Pairs) = %d, want %d", got, len(wantPairs))
	}
	for i, want := range wantPairs {
		t.Run(want.name, func(t *testing.T) {
			pair := report.Pairs[i]
			if pair.Resolution != want.resolution || pair.SearchRank != want.rank || pair.DefaultRank != want.defaultRank {
				t.Errorf("query %q, title %q: (resolution, rank, default rank) = (%q, %d, %d), want (%q, %d, %d)",
					pair.Query, pair.ExpectTitle, pair.Resolution, pair.SearchRank, pair.DefaultRank, want.resolution, want.rank, want.defaultRank)
			}
		})
	}

	got := report.MemSearch
	if report.TotalPairs != 7 || got.Scored != 5 || report.Unresolved != 1 || report.Ambiguous != 1 {
		t.Errorf("(total, scored, unresolved, ambiguous) = (%d, %d, %d, %d), want (7, 5, 1, 1)",
			report.TotalPairs, got.Scored, report.Unresolved, report.Ambiguous)
	}
	for _, metric := range []struct {
		name      string
		got, want float64
	}{
		{"Recall@1", got.RecallAt1, 1.0 / 5.0},
		{"Recall@5", got.RecallAt5, 2.0 / 5.0},
		{"Recall@10", got.RecallAt10, 3.0 / 5.0},
		{"MRR", got.MRR, 153.0 / 550.0},
		{"default Recall@1", got.DefaultRecallAt1, 1.0 / 5.0},
		{"default Recall@5", got.DefaultRecallAt5, 2.0 / 5.0},
		{"default MRR", got.DefaultMRR, 6.0 / 25.0},
	} {
		if !(math.Abs(metric.got-metric.want) <= 1e-12) {
			t.Errorf("%s = %.16g, want %.16g", metric.name, metric.got, metric.want)
		}
	}

	t.Run("zero-scored", func(t *testing.T) {
		s := newTestStore(t)
		report, err := s.Eval(t.Context(), []store.Fixture{
			{Query: "compass", ExpectTitle: "Missing registry"},
		})
		if err != nil {
			t.Fatalf("Eval with no resolvable targets: %v", err)
		}
		if report.Unresolved != 1 || report.MemSearch != (store.SearchMetrics{}) {
			t.Errorf("Unresolved = %d, MemSearch = %+v, want one unresolved and all metrics zero",
				report.Unresolved, report.MemSearch)
		}
	})
}

// --- merged from eval_default_window_test.go ---

// The target carries the query term only in its what field (weight 1, and
// outside the title+learned overlap rerank); seven distractors carry it in the
// title, so the target ranks below the default page of 5 but inside the limit-20
// window.
func TestEval_ReportsDefaultCallSeparatelyFromWindow20(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	save := func(title, what, learned string) {
		t.Helper()
		resp, err := s.Save(ctx, store.SaveRequest{
			TaskType: "eval-window", Kind: "task_pattern", Title: title,
			What: what, Learned: learned,
		})
		if err != nil || resp.Status != "saved" {
			t.Fatalf("seed %q: status=%v err=%v", title, resp, err)
		}
	}
	// Distinct vocabulary per row so near-duplicate dedupe keeps all seven.
	topics := []string{"cache eviction", "retry backoff", "lock contention", "index rebuild", "queue draining", "schema drift", "token refresh"}
	for _, topic := range topics {
		save("Widget "+topic+" lesson", "window fixture for "+topic, "distinct body about "+topic+" only")
	}
	save("Quarterly planning notes", "a widget is mentioned only in this what field", "unrelated planning body")

	rep, err := s.Eval(ctx, []store.Fixture{{Query: "widget", ExpectTitle: "Quarterly planning notes", TaskType: "eval-window", Type: "keyword"}})
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	p := rep.Pairs[0]
	if p.SearchRank <= 5 {
		t.Fatalf("fixture invalid: window-20 rank = %d, want > 5", p.SearchRank)
	}
	if p.DefaultRank != 0 {
		t.Errorf("DefaultRank = %d, want 0 (outside the default page)", p.DefaultRank)
	}
	if rep.MemSearch.DefaultRecallAt5 != 0 {
		t.Errorf("DefaultRecallAt5 = %v, want 0", rep.MemSearch.DefaultRecallAt5)
	}
	if rep.MemSearch.RecallAt10 != 1 {
		t.Errorf("window-20 RecallAt10 = %v, want 1", rep.MemSearch.RecallAt10)
	}
}
