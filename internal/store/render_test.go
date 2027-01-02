package store_test

import (
	"testing"
	"time"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestRenderContext(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	day := func(n int64) int64 { return now.Unix() - n*86400 }
	got := store.RenderContext("sess_1", &store.ContextResponse{
		LastSession: &store.ContextMemory{ID: "mem_01KZMHHCANSWE46PPJRAKR941M", Kind: "session_summary", Title: "Recap, part 1", Learned: "next:\nship it", AuthoredAt: day(0)},
		UserRules: []store.ContextMemory{
			{ID: "a", Kind: "user_rule", Title: "Tabs", Learned: `say "tabs"`, AuthoredAt: day(3), ConflictsWith: []string{"b", "mem_01KZMHHCANSWE46PPJRAKR941M"}},
			{ID: "b", Kind: "user_rule", Title: "Spaces", Learned: "use spaces", AuthoredAt: day(4)},
		},
		Browse: []store.ContextMemory{
			{ID: "c", Kind: "user_rule", Title: "Old rule", AuthoredAt: day(90)},
			{ID: "d", Kind: "error_resolution", Title: "Timeout", AuthoredAt: day(1)},
			{ID: "e", Kind: "task_pattern", Title: "Deploy", AuthoredAt: day(2)},
			{ID: "f", Kind: "error_resolution", Title: "Lock", AuthoredAt: day(5)},
		},
		PendingReviews: []store.PendingReview{{ID: "a", Title: "Tabs", OtherID: "b", OtherTitle: "Spaces"}, {ID: "a", Title: "Tabs", OtherID: "c", OtherTitle: "Old rule"}},
		StubbedCount:   4,
		OmittedCount:   3,
		OmittedByKind:  map[string]int{"user_rule": 2, "task_pattern": 1},
	}, now)
	want := `session_id: sess_1
last_session[1]{id,title,learned,age_days}:
  rakr941m,"Recap, part 1","next:\nship it",0
user_rule[2]{id,title,learned,age_days,conflicts_with}:
  a,Tabs,"say \"tabs\"",3,b rakr941m
  b,Spaces,use spaces,4,
user_rule[1]{id,title,age_days}:
  c,Old rule,90
error_resolution[2]{id,title,age_days}:
  d,Timeout,1
  f,Lock,5
task_pattern[1]{id,title,age_days}:
  e,Deploy,2
pending_reviews[2]{id,title,other_id,other_title}:
  a,Tabs,b,Spaces
  a,,c,Old rule
omitted: 1 task_pattern, 2 user_rule
help: mem_get opens an id in full; mem_search finds omitted lessons`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if got := store.RenderContext("sess_1", &store.ContextResponse{}, now); got != "session_id: sess_1\nno lessons yet" {
		t.Errorf("empty bundle = %q", got)
	}
}

func TestRenderSearch(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	resp := store.SearchCompactResponse{
		Results: []store.SearchCompactRow{{ID: "a", Kind: "user_rule", Title: "Tabs", TaskType: "billing", LearnedPreview: "use tabs", AuthoredAt: now.Unix() - 86400}},
		Total:   7,
		Help:    []string{"open it"},
	}
	want := "results[1 of 7]{id,kind,title,learned_preview,age_days}:\n  a,user_rule,Tabs,use tabs,1\nhelp: open it"
	if got := store.RenderSearch(resp, false, now); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	want = "results[1 of 7]{id,task_type,kind,title,learned_preview,age_days}:\n  a,billing,user_rule,Tabs,use tabs,1\nhelp: open it"
	if got := store.RenderSearch(resp, true, now); got != want {
		t.Errorf("cross-project:\n%s\nwant:\n%s", got, want)
	}
	if got := store.RenderSearch(store.SearchCompactResponse{Message: "no memories matched"}, false, now); got != "results: 0\nno memories matched" {
		t.Errorf("empty = %q", got)
	}
}
