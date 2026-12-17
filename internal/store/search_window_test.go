package store_test

import (
	"context"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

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
