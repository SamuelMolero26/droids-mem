package store_test

import (
	"context"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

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
