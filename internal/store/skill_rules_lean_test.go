//go:build lean_conformance

package store_test

import (
	"fmt"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestSkillRules_Lean(t *testing.T) {
	verdicts := []string{"applicable", "not_applicable", "unsure"}
	want := runSearchLeanModel(t, "SkillRules.lean", verdicts)
	if len(want) != len(verdicts) {
		t.Fatalf("unexpected Lean output %v", want)
	}
	for i, verdict := range verdicts {
		s := newTestStore(t).ForProject("go_style")
		req := userRule("Formatting", "Format code.")
		id := mustSave(t, s, req).ID
		review(t, s, id, verdict)
		visible := func(ref store.SkillRef) bool {
			b, err := s.SkillRules(t.Context(), ref)
			if err != nil {
				t.Fatal(err)
			}
			return len(b.Rules) == 1 && b.Rules[0].ID == id
		}
		initial := visible(skill)
		revised := visible(store.SkillRef{Path: skill.Path, Revision: "v2"})
		req.Force, req.What = true, "New scope"
		mustSave(t, s, req)
		if got := fmt.Sprintf("%t:%t:%t", initial, revised, visible(skill)); got != want[i] {
			t.Errorf("%s visibility: Go = %s, Lean = %s", verdict, got, want[i])
		}
	}
}
