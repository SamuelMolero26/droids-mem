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

func TestRecall_LeanSelection(t *testing.T) {
	// A shared dyadic unit keeps both n and 3*n exactly representable, even
	// when a neighbor of the cutoff becomes the first eligible score.
	const unit = 1 << 51
	const cutoff = 3 * unit / 4
	var args, got []string
	for _, magnitudes := range [][]int64{
		{},
		{unit},
		{0, 0, 0, 0},
		{unit, cutoff - 1, cutoff, cutoff + 1, unit},
		{unit, unit / 2, cutoff / 2, cutoff/2 - 1, cutoff/2 + 1},
		{unit / 2, unit, 0, unit / 2, unit / 2, unit},
	} {
		// Exercise every eligibility mask, including holes before the anchor
		// and between passing hits. Compare positions, not just scores or counts.
		for mask := range 1 << len(magnitudes) {
			eligible := make(map[string]bool)
			var rows []string
			var hits []store.SearchResult
			for i, n := range magnitudes {
				id := fmt.Sprint(i)
				flag := (mask >> i) & 1
				eligible[id] = flag == 1
				rows = append(rows, fmt.Sprintf("%d,%d", n, flag))
				hits = append(hits, store.SearchResult{ID: id, Score: -float64(n) / unit})
			}
			args = append(args, strings.Join(rows, ";"))
			var ids []string
			for _, hit := range selectRecall(hits, func(id string) bool { return eligible[id] }) {
				ids = append(ids, hit.ID)
			}
			got = append(got, "["+strings.Join(ids, ",")+"]")
		}
	}

	spec := filepath.Join("..", "..", "formal", "lean", "RecallSelection.lean")
	cmd := exec.CommandContext(t.Context(), "lean", append([]string{"--run", spec}, args...)...) // #nosec G204 -- fixed binary and spec path
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lean: %v\n%s", err, out)
	}
	want := strings.Fields(string(out))
	if len(want) != len(args) || len(args) == 0 {
		t.Fatalf("lean answered %d of %d cases", len(want), len(args))
	}
	for i, result := range got {
		if result != want[i] {
			t.Fatalf("magnitude,eligible %q: Go %s, Lean %s", args[i], result, want[i])
		}
	}
	t.Logf("%d cases compared, 0 mismatches", len(args))
}
