//go:build lean_conformance

package store_test

import (
	"fmt"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// Compare actual reads and transactional replacements, not a second
// implementation of the policy in Go. IDs 1 and 2 map to the Lean fixture.
func TestProject_LeanIsolation(t *testing.T) {
	projects := map[int]string{10: "my.repo", 20: "myrepo"}
	type scenario struct {
		access string
		bound  string
		claim  int
		target int
	}
	var cases []scenario
	var args []string
	for _, a := range []struct{ access, bound string }{
		{"missing", ""}, {"ambiguous", ""}, {"discovery", ""}, {"10", projects[10]}, {"20", projects[20]},
	} {
		for _, claim := range []int{10, 20} {
			for _, target := range []int{1, 2} {
				cases = append(cases, scenario{a.access, a.bound, claim, target})
				args = append(args, fmt.Sprintf("%s,%d,%d", a.access, claim, target))
			}
		}
	}
	want := runSearchLeanModel(t, "ProjectIsolation.lean", args)
	if len(want) != len(cases) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(cases))
	}
	for i, tc := range cases {
		t.Run(args[i], func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			var ids [3]string
			for id := 1; id <= 2; id++ {
				req := userRule("Database policy", "Use PostgreSQL")
				req.TaskType = projects[id*10]
				r, err := s.Save(ctx, req)
				if err != nil || r.Status != "saved" {
					t.Fatalf("seed %d: %+v, %v", id, r, err)
				}
				ids[id] = r.ID
			}
			agent := s.ForProject(tc.bound)
			target := ids[tc.target]
			results, err := agent.Search(ctx, store.SearchRequest{
				Query: "PostgreSQL", AllProjects: tc.access == "discovery",
			})
			if err != nil && tc.access != "ambiguous" && tc.access != "missing" {
				t.Fatal(err)
			}
			visible := results != nil && containsID(results.Results, target)
			req := userRule("Replacement engine", "Install SQLite instead")
			req.TaskType, req.Supersedes = projects[tc.claim], target
			res, err := agent.Save(ctx, req)
			accepted := err == nil
			if err != nil {
				mustValidationError(t, err)
			}
			if got := fmt.Sprintf("%t,%t", visible, accepted); got != want[i] {
				t.Errorf("Go read,commit = %s, Lean isolation = %s", got, want[i])
			}
			if accepted && (res.Status != "saved" || res.Superseded != target) {
				t.Fatalf("incomplete replacement: %+v", res)
			}
			for _, id := range ids[1:] {
				m, err := s.GetRow(ctx, id)
				if err != nil || (m == nil) != (accepted && id == target) {
					t.Fatalf("unexpected effect on %s: %+v, %v", id, m, err)
				}
			}
			if counts, err := s.Counts(ctx); err != nil || counts.Total != 2 {
				t.Fatalf("partial transaction: %+v, %v", counts, err)
			}
		})
	}
}
