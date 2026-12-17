//go:build lean_conformance

package store_test

import (
	"math"
	"math/big"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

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

func runSearchLeanModel(t *testing.T, model string, args []string) []string {
	t.Helper()
	path := filepath.Join("..", "..", "formal", "lean", model)
	out, err := exec.CommandContext(t.Context(), "lean", append([]string{"--run", path}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("Lean proof/model %s: %v\n%s", model, err, out)
	}
	return strings.Fields(string(out))
}
