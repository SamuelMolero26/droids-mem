//go:build lean_conformance

package store_test

import (
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// Each case goes through a real save, so the model is compared against the
// stored fingerprint rather than a second normalizer written here.
func TestIdentity_LeanConformance(t *testing.T) {
	type claim struct{ project, kind, title, learned string }
	rule := func(title, learned string) claim { return claim{"app", "user_rule", title, learned} }
	tabs := rule("Indentation", "Use tabs not spaces")
	cases := [][2]claim{
		{tabs, tabs},
		{tabs, rule("INDENTATION!!!", "use  tabs\tnot\nspaces.")},
		{tabs, rule("Indentation", "Use spaces not tabs")},
		{tabs, rule("Indentation", "Never use tabs not spaces")},
		{tabs, rule("Indentation Use", "tabs not spaces")},
		{tabs, claim{"other", "user_rule", tabs.title, tabs.learned}},
		{tabs, claim{"app", "task_pattern", tabs.title, tabs.learned}},
		{rule("Version", "pin v1.2"), rule("Version", "pin v12")},
		{rule("Flag", "pass -x"), rule("Flag", "pass x")},
		{rule("Año", "usar ñ"), rule("Ano", "usar n")},
		{rule("Case", "ÉTÉ"), rule("Case", "été")},
		{rule("Space", "a\u00a0b"), rule("Space", "a b")},
		{rule("Feed", "a\fb"), rule("Feed", "a b")},
		{rule("Dots", "wait ... go"), rule("Dots", "wait go")},
		{rule("Quote", `say "no"`), rule("Quote", "say no")},
	}
	var args []string
	for _, tc := range cases {
		for _, c := range tc {
			args = append(args, c.project, c.kind, c.title, c.learned)
		}
	}
	want := runSearchLeanModel(t, "MemoryIdentity.lean", args)
	if len(want) != len(cases) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(cases))
	}
	for i, tc := range cases {
		s := newTestStore(t)
		var got string
		for _, c := range tc {
			res, err := s.Save(t.Context(), store.SaveRequest{
				TaskType: c.project, Kind: c.kind, Title: c.title, What: "context", Learned: c.learned,
			})
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			got = "false"
			if res.Reason == "duplicate" {
				got = "true"
			}
		}
		if got != want[i] {
			t.Errorf("%q: Go duplicate = %s, Lean = %s", tc, got, want[i])
		}
	}
}
