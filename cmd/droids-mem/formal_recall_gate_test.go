//go:build lean_conformance

package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// Run with the pinned Lean toolchain on PATH:
// go test -tags lean_conformance -run '^TestRecall_LeanGate' ./cmd/droids-mem
//
// Go's recallCandidateMatch must agree with formal/lean/RecallGate.lean on every
// project size and match list in the grid. Sizes and document counts sit on the
// 2% and 20% boundaries, where float division could diverge from exact fractions.
func TestRecall_LeanGate(t *testing.T) {
	var palette []store.RecallTermMatch
	for _, docs := range []int{1, 2, 5, 10, 50} {
		palette = append(palette, store.RecallTermMatch{Documents: docs}, store.RecallTermMatch{Documents: docs, InTitle: true})
	}
	lists := [][]store.RecallTermMatch{nil}
	for _, a := range palette {
		lists = append(lists, []store.RecallTermMatch{a})
		for _, b := range palette {
			lists = append(lists, []store.RecallTermMatch{a, b})
			for _, c := range palette {
				lists = append(lists, []store.RecallTermMatch{a, b, c})
			}
		}
	}

	type gateCase struct {
		size    int
		matches []store.RecallTermMatch
	}
	var cases []gateCase
	var args []string
	for _, size := range []int{5, 10, 25, 49, 50, 51, 100, 250, 1000} {
		for _, ms := range lists {
			valid := true
			parts := []string{fmt.Sprint(size)}
			for _, m := range ms {
				valid = valid && m.Documents <= size
				flag := 0
				if m.InTitle {
					flag = 1
				}
				parts = append(parts, fmt.Sprintf("%d,%d", m.Documents, flag))
			}
			if valid {
				cases = append(cases, gateCase{size, ms})
				args = append(args, strings.Join(parts, ";"))
			}
		}
	}

	spec := filepath.Join("..", "..", "formal", "lean", "RecallGate.lean")
	out, err := exec.CommandContext(t.Context(), "lean", append([]string{"--run", spec}, args...)...).CombinedOutput() // #nosec G204 -- fixed binary and spec path
	if err != nil {
		t.Fatalf("lean: %v\n%s", err, out)
	}
	want := strings.Fields(string(out))
	if len(want) != len(cases) {
		t.Fatalf("lean answered %d of %d cases", len(want), len(cases))
	}
	var mismatches int
	for i, c := range cases {
		if got := fmt.Sprint(recallCandidateMatch(c.matches, c.size)); got != want[i] {
			if mismatches++; mismatches <= 5 {
				t.Errorf("size %d matches %v: Go %s, Lean %s", c.size, c.matches, got, want[i])
			}
		}
	}
	t.Logf("%d cases compared, %d mismatches", len(cases), mismatches)
}
