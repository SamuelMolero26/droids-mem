package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// saveAt saves a memory and sets when it was recorded.
func saveAt(t *testing.T, s *store.Store, db *sql.DB, req store.SaveRequest, at int64) string {
	t.Helper()
	id := mustSave(t, s, req).ID
	if _, err := db.Exec(`UPDATE memories SET created_at=?, updated_at=? WHERE id=?`, at, at, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func setPin(t *testing.T, s *store.Store, id string, pinned bool) {
	t.Helper()
	if p, err := s.Pin(t.Context(), id, pinned); err != nil || p == nil || p.ID != id {
		t.Fatalf("pin %s %t: %+v %v", id, pinned, p, err)
	}
}

func recap(title string) store.SaveRequest {
	return store.SaveRequest{TaskType: "go_style", Kind: "session_summary", Title: title, What: "Work.", Learned: "Did " + title}
}

func TestPin_RuleLeadsContext(t *testing.T) {
	s, db := newTestStoreWithConn(t)
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = saveAt(t, s, db, userRule(fmt.Sprintf("Rule %d", i), fmt.Sprintf("Do thing %d.", i)), int64(100+i))
	}
	oldRecap := saveAt(t, s, db, recap("old"), 50)
	newRecap := saveAt(t, s, db, recap("new"), 60)
	setPin(t, s, oldRecap, true)
	order := func(mode store.ContextMode) []string {
		t.Helper()
		resp, err := s.Context(t.Context(), store.ContextRequest{TaskType: "go_style", Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		if resp.LastSession == nil || resp.LastSession.ID != newRecap {
			t.Errorf("%s: a pinned recap replaced the last session: %+v", mode, resp.LastSession)
		}
		var got []string
		for _, r := range resp.UserRules {
			if r.Learned == "" {
				t.Errorf("%s: rule %s has no text", mode, r.ID)
			}
			got = append(got, r.ID)
		}
		return got
	}
	setPin(t, s, ids[0], true)
	want := []string{ids[0], ids[7], ids[6], ids[5], ids[4]}
	for _, mode := range []store.ContextMode{store.ModeOrient, store.ModeRefresh} {
		if got := order(mode); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want the pinned rule first: %v", mode, got, want)
		}
	}
	setPin(t, s, ids[0], false)
	if got := order(store.ModeRefresh); slices.Contains(got, ids[0]) {
		t.Error("unpinned rule kept its slot")
	}
}

// Losing a pin silently is the failure pinning exists to prevent.
func TestPin_SurvivesEdits(t *testing.T) {
	s, db := newTestStoreWithConn(t)
	pinned := func(id string) bool {
		t.Helper()
		var v bool
		if err := db.QueryRow(`SELECT pinned FROM memories WHERE id=?`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	req := userRule("Indentation", "Use tabs not spaces")
	id := mustSave(t, s, req).ID
	setPin(t, s, id, true)
	req.What, req.Force = "Edited", true
	mustSave(t, s, req)
	if !pinned(id) {
		t.Error("an edit removed the pin")
	}
	next := userRule("Indentation", "Use spaces not tabs")
	next.Supersedes = id
	replaced := mustSave(t, s, next).ID
	if !pinned(replaced) {
		t.Error("a replacement lost the pin")
	}
	judged := mustSave(t, s, userRule("Indentation", "Use tabs not spaces anywhere")).ID
	if _, err := s.Judge(t.Context(), store.JudgeRequest{ID: judged, OtherID: replaced, Verdict: "supersedes", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if !pinned(judged) {
		t.Error("a judged replacement lost the pin")
	}
	plain := mustSave(t, s, userRule("Evidence", "Ask first.")).ID
	if pinned(plain) {
		t.Error("a new rule was born pinned")
	}
	// A bulk prune skips pins; naming the memory does not.
	if _, err := s.Prune(t.Context(), store.PruneRequest{Kind: "user_rule", Apply: true}); err != nil {
		t.Fatal(err)
	}
	if rowExists(t, db, plain) || !rowExists(t, db, judged) {
		t.Error("bulk prune must delete the plain rule and keep the pinned one")
	}
	if _, err := s.Prune(t.Context(), store.PruneRequest{ID: judged, Apply: true}); err != nil || rowExists(t, db, judged) {
		t.Errorf("prune by id must delete a pinned rule: %v", err)
	}
}

func TestPin_Limits(t *testing.T) {
	s := newTestStore(t)
	var ids []string
	for i := range 6 {
		ids = append(ids, mustSave(t, s, userRule(fmt.Sprintf("Rule %d", i), fmt.Sprintf("Do thing %d.", i))).ID)
	}
	for _, id := range ids[:5] {
		setPin(t, s, id, true)
	}
	setPin(t, s, ids[0], true) // pinning again is not a sixth pin
	code := func(id string) string {
		t.Helper()
		_, err := s.Pin(t.Context(), id, true)
		ve, ok := errors.AsType[*store.ValidationError](err)
		if !ok {
			t.Fatalf("pin %s: %v", id, err)
		}
		return ve.Code
	}
	if got := code(ids[5]); got != "pin_limit" {
		t.Errorf("sixth rule: %s", got)
	}
	setPin(t, s, mustSave(t, s, recap("first")).ID, true)
	other := userRule("Elsewhere", "Do it.")
	other.TaskType = "other"
	setPin(t, s, mustSave(t, s, other).ID, true)
	lesson := userRule("Lesson", "Learned.")
	lesson.Kind = "task_pattern"
	if got := code(mustSave(t, s, lesson).ID); got != "pin_kind" {
		t.Errorf("lesson: %s", got)
	}
	if p, err := s.Pin(t.Context(), "mem_missing", true); err != nil || p != nil {
		t.Errorf("missing memory: %+v %v", p, err)
	}
	pins, err := s.Pins(t.Context())
	if err != nil || len(pins) != 7 {
		t.Errorf("pins: %d %v", len(pins), err)
	}
}

// Agents pin through a project-bound store.
func TestPin_ProjectBound(t *testing.T) {
	base := newTestStore(t)
	mine := mustSave(t, base, userRule("Mine", "Do it.")).ID
	foreign := userRule("Foreign", "Do that.")
	foreign.TaskType = "other"
	theirs := mustSave(t, base, foreign).ID
	setPin(t, base, theirs, true)
	agent := base.ForProject("go_style")
	for _, pinned := range []bool{true, false} {
		if _, err := agent.Pin(t.Context(), theirs, pinned); err == nil {
			t.Errorf("an agent changed another project's pin to %t", pinned)
		}
	}
	if _, err := base.ForProject("").Pin(t.Context(), mine, true); err == nil {
		t.Error("an unbound agent pinned a memory")
	}
	if p, err := agent.Pin(t.Context(), store.ShortID(mine), true); err != nil || p == nil || p.ID != mine {
		t.Errorf("short id: %+v %v", p, err)
	}
	if pins, err := agent.Pins(t.Context()); err != nil || len(pins) != 1 || pins[0].ID != mine {
		t.Errorf("an agent sees other projects' pins: %+v %v", pins, err)
	}
}

// Replacing deletes the old memory for good, so an agent needs the user's word
// before it does that to a pinned one.
func TestPin_AgentReplacementNeedsConfirmation(t *testing.T) {
	s := newTestStore(t).ForProject("go_style")
	old := mustSave(t, s, userRule("Indentation", "Use tabs not spaces")).ID
	setPin(t, s, old, true)
	next := userRule("Indentation", "Use spaces not tabs")
	next.Supersedes = old
	_, err := s.Save(t.Context(), next)
	if ve, ok := errors.AsType[*store.ValidationError](err); !ok || ve.Code != "pinned_target" {
		t.Fatalf("replaced a pinned rule without asking: %v", err)
	}
	// The way the refusal describes: save it, ask, then confirm.
	next.Supersedes = ""
	id := mustSave(t, s, next).ID
	if _, err := s.Judge(t.Context(), store.JudgeRequest{ID: id, OtherID: old, Verdict: "supersedes", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if pins, err := s.Pins(t.Context()); err != nil || len(pins) != 1 || pins[0].ID != id {
		t.Errorf("the confirmed replacement is not the pinned rule: %+v %v", pins, err)
	}
}
