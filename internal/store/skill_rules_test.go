package store_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

var skill = store.SkillRef{Path: "skills/review/SKILL.md", Revision: "v1"}

func review(t *testing.T, s *store.Store, id, verdict string) string {
	t.Helper()
	r, err := s.BeginSkillReview(t.Context(), skill, id)
	if err != nil || r.ID != id || r.Ticket == "" || r.Learned == "" {
		t.Fatalf("review: %+v %v", r, err)
	}
	if verdict != "" {
		if err := s.JudgeSkillRule(t.Context(), skill, id, r.Ticket, verdict); err != nil {
			t.Fatal(err)
		}
	}
	return r.Ticket
}

func TestSkillRules(t *testing.T) {
	ctx := t.Context()
	base, db := newTestStoreWithConn(t)
	s := base.ForProject("go_style")
	req := userRule("Go formatting", "Format the patch.")
	id := mustSave(t, s, req).ID
	for _, other := range []*store.Store{base, base.ForProject(""), base.ForProject("other")} {
		if _, err := other.BeginSkillReview(ctx, skill, id); err == nil {
			t.Error("out-of-scope review")
		}
	}
	notRule := userRule("Test", "Tested.")
	notRule.Kind = "task_pattern"
	if _, err := s.BeginSkillReview(ctx, skill, mustSave(t, s, notRule).ID); err == nil {
		t.Error("non-rule accepted")
	}
	old := review(t, s, id, "")
	first := review(t, s, id, "")
	for _, stale := range []string{old, ""} {
		if s.JudgeSkillRule(ctx, skill, id, stale, "applicable") == nil {
			t.Fatal("stale ticket accepted")
		}
	}
	if err := s.JudgeSkillRule(ctx, skill, id, first, "applicable"); err != nil {
		t.Fatal(err)
	}
	if s.JudgeSkillRule(ctx, skill, id, first, "unsure") == nil {
		t.Fatal("ticket replay")
	}
	for i := range 7 {
		mustSave(t, s, userRule(fmt.Sprintf("Other %d", i), "Unrelated."))
	}
	bundle, err := s.SkillRules(ctx, skill)
	if err != nil || len(bundle.Rules) != 1 || bundle.Rules[0].ID != id || bundle.Rules[0].Learned != req.Learned || bundle.Incomplete {
		t.Fatalf("approved older rule: %+v %v", bundle, err)
	}
	var count int
	if err := db.QueryRow("SELECT expand_count FROM memories WHERE id=?", id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expand_count=%d: %v", count, err)
	}
	other, err := base.ForProject("other").SkillRules(ctx, skill)
	if err != nil || len(other.Rules) != 0 {
		t.Fatalf("project boundary: %+v %v", other, err)
	}
	req.Force = true
	mustSave(t, s, req)
	if b, err := s.SkillRules(ctx, skill); err != nil || len(b.Rules) != 1 {
		t.Fatal("no-op invalidated approval", err)
	}
	changed := req
	changed.What = "Changed scope"
	mustSave(t, s, changed)
	mustSave(t, s, req)
	if b, err := s.SkillRules(ctx, skill); err != nil || len(b.Rules) != 0 {
		t.Fatal("edit/revert revived approval", err)
	}
	pending := review(t, s, id, "")
	mustSave(t, s, changed)
	if s.JudgeSkillRule(ctx, skill, id, pending, "applicable") == nil {
		t.Fatal("late approval accepted")
	}
	review(t, s, id, "applicable")
	newRule := userRule("Replacement", "Use a different format.")
	newRule.Supersedes = id
	mustSave(t, s, newRule)
	if b, err := s.SkillRules(ctx, skill); err != nil || len(b.Rules) != 0 {
		t.Fatalf("replacement inherited approval: %+v %v", b, err)
	}
}

func TestSkillRulesBounded(t *testing.T) {
	s := newTestStore(t).ForProject("go_style")
	for i := range 6 {
		id := mustSave(t, s, userRule(fmt.Sprintf("Rule %d", i), "Read before changing.")).ID
		review(t, s, id, "applicable")
	}
	if b, err := s.SkillRules(t.Context(), skill); err != nil || len(b.Rules) != 5 || !b.Incomplete {
		t.Fatalf("overflow: %+v %v", b, err)
	}
}

// An approval that stopped counting must not look like one never given.
func TestSkillRulesNeedReview(t *testing.T) {
	s := newTestStore(t).ForProject("go_style")
	ids := map[string]string{}
	rule := func(name string) store.SaveRequest { return userRule("Rule "+name, "Learned "+name) }
	for _, verdict := range []string{"applicable", "not_applicable", "unsure", ""} {
		ids[verdict] = mustSave(t, s, rule(verdict)).ID
		review(t, s, ids[verdict], verdict)
	}
	check := func(name string, ref store.SkillRef, rules int, verdicts ...string) {
		t.Helper()
		var want []string
		for _, v := range verdicts {
			want = append(want, ids[v])
		}
		slices.Sort(want)
		b, err := s.SkillRules(t.Context(), ref)
		if err != nil || len(b.Rules) != rules || !slices.Equal(b.NeedsReview, want) {
			t.Errorf("%s: %+v %v, want %d rules and %v to review", name, b, err, rules, want)
		}
	}
	check("unfinished review", skill, 1, "")
	check("edited skill", store.SkillRef{Path: skill.Path, Revision: "v2"}, 0, "applicable", "")
	edited := rule("applicable")
	edited.Force, edited.What = true, "New scope"
	mustSave(t, s, edited)
	check("edited rule", skill, 0, "applicable", "")
}

// Rules are stored by raw size but delivered JSON-escaped, so five valid rules
// can exceed the transport budget. Deliver what fits instead of nothing.
func TestSkillRulesFitResponse(t *testing.T) {
	s := newTestStore(t).ForProject("go_style")
	for i := range 3 {
		id := mustSave(t, s, userRule(fmt.Sprintf("Rule %d", i), fmt.Sprint(i, strings.Repeat("<", 4000)))).ID
		review(t, s, id, "applicable")
	}
	b, err := s.SkillRules(t.Context(), skill)
	if err != nil || len(b.Rules) != 1 || !b.Incomplete {
		t.Fatalf("rules=%d incomplete=%t: %v", len(b.Rules), b.Incomplete, err)
	}
	if out, err := json.Marshal(b); err != nil || len(out)+1 > store.MaxContextResponseBytes {
		t.Fatalf("encoded %d bytes: %v", len(out), err)
	}
}
