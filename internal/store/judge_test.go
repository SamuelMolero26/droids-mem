package store_test

import (
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func mustSave(t *testing.T, s *store.Store, req store.SaveRequest) *store.SaveResponse {
	t.Helper()
	res, err := s.Save(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestSave_SurfacesContradictionsAsRelated(t *testing.T) {
	for name, tc := range map[string]struct{ title, first, second string }{
		"reversed": {"Indentation", "Use tabs not spaces", "Use spaces not tabs"},
		"negated":  {"Indentation", "Use tabs not spaces in all of these project source files", "Never use tabs not spaces in all of these project source files"},
		"issue":    {"Tabs for indentation", "Always indent with tabs in this repo.", "Always indent with spaces; tabs are banned in this repo."},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			first := mustSave(t, s, userRule(tc.title, tc.first))

			preview := userRule(tc.title, tc.second)
			preview.DryRun = true
			for _, req := range []store.SaveRequest{preview, userRule(tc.title, tc.second)} {
				res := mustSave(t, s, req)
				if res.Status != "saved" || len(res.Related) != 1 || res.Related[0].ID != first.ID {
					t.Fatalf("dry_run=%t: %+v", req.DryRun, res)
				}
			}
		})
	}
}

func TestSave_RelatedStaysInsideProjectKindAndScope(t *testing.T) {
	s := newTestStore(t)
	base := userRule("Indentation", "Use tabs not spaces")
	other := base
	other.TaskType = "other"
	kind := base
	kind.Kind = "task_pattern"
	shared := base
	shared.Scope = "shared"
	shared.Learned = "Use tabs not spaces here"
	for _, req := range []store.SaveRequest{other, kind, shared} {
		mustSave(t, s, req)
	}
	if res := mustSave(t, s, userRule("Indentation", "Use spaces not tabs")); len(res.Related) != 0 {
		t.Fatalf("related crossed a boundary: %+v", res.Related)
	}
}

// pair saves two contradicting rules and returns (newer, older).
func pair(t *testing.T, s *store.Store) (string, string) {
	t.Helper()
	old := mustSave(t, s, userRule("Indentation", "Use tabs not spaces"))
	new := mustSave(t, s, userRule("Indentation", "Use spaces not tabs"))
	return new.ID, old.ID
}

func TestJudge_WarnsOnEveryReadPath(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	newID, oldID := pair(t, s)

	bundle := func() *store.ContextResponse {
		c, err := s.Context(ctx, store.ContextRequest{TaskType: userRule("", "").TaskType})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if p := bundle().PendingReviews; len(p) != 1 || p[0].ID != newID || p[0].OtherID != oldID {
		t.Fatalf("pending reviews: %+v", p)
	}
	if _, err := s.Judge(ctx, store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: "conflicts"}); err != nil {
		t.Fatal(err)
	}
	c := bundle()
	if len(c.PendingReviews) != 0 || len(c.UserRules) != 2 || len(c.UserRules[0].ConflictsWith) != 1 {
		t.Fatalf("context: %+v", c)
	}
	found, err := s.Search(ctx, store.SearchRequest{Query: "tabs spaces"})
	if err != nil || len(found.Results) != 2 || len(found.Results[0].ConflictsWith) != 1 {
		t.Fatalf("search: %+v, %v", found, err)
	}
	if compact := store.ToCompactSearchResponse(found, ""); len(compact.Results[0].ConflictsWith) != 1 {
		t.Fatalf("compact search: %+v", compact)
	}
	m, err := s.Get(ctx, oldID)
	if err != nil || len(m.Related) != 1 || m.Related[0].ID != newID || m.Related[0].Verdict != "conflicts" {
		t.Fatalf("get: %+v, %v", m, err)
	}
}

func TestJudge_EditingEitherLessonDropsTheVerdict(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	newID, oldID := pair(t, s)
	edit := userRule("Indentation", "Use tabs not spaces")
	edit.What, edit.Force = "a different context", true
	mustSave(t, s, edit)
	_, err := s.Judge(ctx, store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: "supersedes", Confirmed: true})
	mustValidationError(t, err)
	if m, err := s.GetRow(ctx, oldID); err != nil || m == nil {
		t.Fatalf("stale verdict deleted the lesson: %v", err)
	}
	// Rejected once: after re-reading, the agent can judge the current text.
	if _, err := s.Judge(ctx, store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: "conflicts"}); err != nil {
		t.Fatal(err)
	}
}

// An agent may find a contradiction itself, through search.
func TestJudge_PairNoSaveSurfaced(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	old := mustSave(t, s, userRule("Branch base", "Branch from develop"))
	new := mustSave(t, s, userRule("Release flow", "Cut everything off main"))
	pattern := userRule("Release flow", "Cut everything off main")
	pattern.Kind = "task_pattern"
	other := mustSave(t, s, pattern)
	if len(new.Related) != 0 {
		t.Fatalf("precondition: %+v", new.Related)
	}
	for _, target := range []string{other.ID, new.ID, "mem_missing"} {
		_, err := s.Judge(ctx, store.JudgeRequest{ID: new.ID, OtherID: target, Verdict: "supersedes", Confirmed: true})
		mustValidationError(t, err)
	}
	res, err := s.Judge(ctx, store.JudgeRequest{ID: new.ID, OtherID: old.ID, Verdict: "supersedes", Confirmed: true})
	if err != nil || res.Retired != old.ID {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestJudge_CannotActFromAnotherProject(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	newID, oldID := pair(t, s)
	for _, project := range []string{"other", ""} {
		_, err := s.ForProject(project).Judge(ctx, store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: "supersedes", Confirmed: true})
		mustValidationError(t, err)
	}
	if counts, err := s.Counts(ctx); err != nil || counts.Total != 2 {
		t.Fatalf("foreign verdict deleted a lesson: %+v, %v", counts, err)
	}
}

func TestJudge_WarnsOnIssueRecall(t *testing.T) {
	s := newTestStore(t)
	old := mustSave(t, s, userRule("Indentation #12", "Use tabs not spaces"))
	new := mustSave(t, s, userRule("Indentation #12", "Use spaces not tabs"))
	if _, err := s.Judge(t.Context(), store.JudgeRequest{ID: new.ID, OtherID: old.ID, Verdict: "conflicts"}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.RecallIssues(t.Context(), userRule("", "").TaskType, []string{"#12"}, nil, 3)
	if err != nil || len(hits) != 2 || len(hits[0].ConflictsWith) != 1 {
		t.Fatalf("issue recall: %+v, %v", hits, err)
	}
}

// Context and tags are not the claim: a wordy `what` must not hide a reversal.
func TestSave_RelatedIgnoresContextVerbosity(t *testing.T) {
	s := newTestStore(t)
	first := mustSave(t, s, userRule("Branch base", "Branch every fix from develop."))
	req := userRule("Branch base", "Branch every fix from main from now on; develop is obsolete.")
	req.What = "The user reported that the integration branch was deleted yesterday during repository cleanup, so earlier workflow guidance no longer applies to anyone."
	req.Tags = "git branching workflow release process"
	res := mustSave(t, s, req)
	if len(res.Related) != 1 || res.Related[0].ID != first.ID {
		t.Fatalf("related = %+v", res.Related)
	}
}
