package store_test

import (
	"encoding/json"
	"errors"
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
		if err := s.JudgeSkillRule(t.Context(), skill, id, r.Ticket, verdict, ""); err != nil {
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
		if s.JudgeSkillRule(ctx, skill, id, stale, "applicable", "") == nil {
			t.Fatal("stale ticket accepted")
		}
	}
	if err := s.JudgeSkillRule(ctx, skill, id, first, "applicable", ""); err != nil {
		t.Fatal(err)
	}
	if s.JudgeSkillRule(ctx, skill, id, first, "unsure", "") == nil {
		t.Fatal("ticket replay")
	}
	for i := range 7 {
		mustSave(t, s, userRule(fmt.Sprintf("Other %d", i), "Unrelated."))
	}
	bundle, err := s.SkillRules(ctx, skill)
	if err != nil || len(bundle.Rules) != 1 || bundle.Rules[0].ID != id || bundle.Rules[0].Text != req.Learned {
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
	if s.JudgeSkillRule(ctx, skill, id, pending, "applicable", "") == nil {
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

// A skill pays for its rules on every use, so an approval that does not fit is
// refused while somebody can still shorten it, never dropped later.
func TestSkillRulesBudget(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t).ForProject("go_style")
	ref := skill
	begin := func(title, learned string) (id, ticket string) {
		t.Helper()
		id = mustSave(t, s, userRule(title, learned)).ID
		r, err := s.BeginSkillReview(ctx, ref, id)
		if err != nil {
			t.Fatal(err)
		}
		return id, r.Ticket
	}
	prompt := func() string {
		t.Helper()
		b, err := s.SkillRules(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		return b.PromptText()
	}
	refused := func(name, field string, err error) {
		t.Helper()
		if ve, ok := errors.AsType[*store.ValidationError](err); !ok || ve.Field != field || prompt() != "" {
			t.Errorf("%s: err=%v prompt=%q", name, err, prompt())
		}
	}
	id, ticket := begin("Story", "In March a fixture leaked. "+strings.Repeat("Then more happened. ", 20))
	refused("long rule", "text", s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", ""))
	refused("secret", "text", s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", "Mail zed@example.org first."))
	refused("text without approval", "text", s.JudgeSkillRule(ctx, ref, id, ticket, "unsure", "Isolate fixtures."))
	// A refusal leaves the ticket usable.
	if err := s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", " Isolate\n fixtures. "); err != nil {
		t.Fatal(err)
	}
	if got := prompt(); got != "Approved rules:\n- Isolate fixtures.\n" {
		t.Fatalf("prompt = %q", got)
	}
	// Bytes, not characters, and every rule of the skill shares the budget.
	free := store.MaxSkillRuleBytes - len(prompt()) - len("- \n")
	id, ticket = begin("Second", "Another long story. "+strings.Repeat("x", 200))
	wide := "é" + strings.Repeat("x", free-1)
	if err := s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", wide); err == nil {
		t.Fatal("accepted one byte too many")
	}
	if err := s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", wide[:len(wide)-1]); err != nil {
		t.Fatal(err)
	}
	if got := len(prompt()); got != store.MaxSkillRuleBytes {
		t.Errorf("prompt is %d bytes", got)
	}
	// Another version of the skill has its own approvals, so its own budget.
	ref.Revision = "v2"
	id, ticket = begin("Third", "Ask first.")
	if err := s.JudgeSkillRule(ctx, ref, id, ticket, "applicable", ""); err != nil {
		t.Fatal(err)
	}
}

// Two rules an operator marked as conflicting must not reach an agent together,
// whichever was recorded first: the conflict or the approvals.
func TestSkillRulesConflict(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t).ForProject("go_style")
	tabs := mustSave(t, s, userRule("Indentation", "Indent with tabs.")).ID
	spaces := mustSave(t, s, userRule("Whitespace", "Indent with spaces.")).ID
	other := mustSave(t, s, userRule("Evidence", "Ask first.")).ID
	check := func(name string, rules, toReview []string) {
		t.Helper()
		b, err := s.SkillRules(ctx, skill)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, r := range b.Rules {
			got = append(got, r.ID)
		}
		slices.Sort(rules)
		slices.Sort(toReview)
		if !slices.Equal(got, rules) || !slices.Equal(b.NeedsReview, toReview) {
			t.Errorf("%s: rules %v to review %v", name, got, b.NeedsReview)
		}
	}
	for _, id := range []string{tabs, spaces, other} {
		review(t, s, id, "applicable")
	}
	if _, err := s.Judge(ctx, store.JudgeRequest{ID: tabs, OtherID: spaces, Verdict: "conflicts"}); err != nil {
		t.Fatal(err)
	}
	check("conflict found after approval", []string{other}, []string{tabs, spaces})
	review(t, s, spaces, "not_applicable")
	check("one side rejected", []string{tabs, other}, nil)
	ticket := review(t, s, spaces, "")
	err := s.JudgeSkillRule(ctx, skill, spaces, ticket, "applicable", "")
	if ve, ok := errors.AsType[*store.ValidationError](err); !ok || ve.Code != "rule_conflict" {
		t.Fatalf("approved a conflicting rule: %v", err)
	}
	if err := s.JudgeSkillRule(ctx, skill, spaces, ticket, "not_applicable", ""); err != nil {
		t.Fatalf("a refusal used up the ticket: %v", err)
	}
	check("after the refusal", []string{tabs, other}, nil)
}

// Hundreds of withdrawn approvals must not crowd out the rules that still hold.
func TestSkillRulesReviewListBounded(t *testing.T) {
	s, db := newTestStoreWithConn(t)
	s = s.ForProject("go_style")
	review(t, s, mustSave(t, s, userRule("Live", "Ask first.")).ID, "applicable")
	if _, err := db.Exec(`
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<3000)
		INSERT INTO memories(id,session_id,task_type,kind,title,what,learned,fingerprint,created_at,updated_at)
		SELECT printf('mem_%026d',i),'s','go_style','user_rule','t','w','l','fp'||i,1,1 FROM n;
		INSERT INTO skill_rules(task_type,skill,revision,rule_id,verdict)
		SELECT 'go_style','skills/review/SKILL.md','v1',id,'stale' FROM memories WHERE title='t'`); err != nil {
		t.Fatal(err)
	}
	b, err := s.SkillRules(t.Context(), skill)
	if err != nil || len(b.Rules) != 1 || b.NeedsReviewTotal != 3000 {
		t.Fatalf("rules=%d total=%d: %v", len(b.Rules), b.NeedsReviewTotal, err)
	}
	if out, err := json.Marshal(b); err != nil || len(out) > 1000 {
		t.Fatalf("encoded %d bytes: %v", len(out), err)
	}
}
