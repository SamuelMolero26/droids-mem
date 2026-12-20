//go:build lean_conformance

package store_test

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestCandidates_LeanConformance(t *testing.T) {
	rng := rand.New(rand.NewPCG(266, 1)) //nolint:gosec // reproducible inputs
	var args, got []string
	for range 200 {
		var rows []string
		var cands []store.Scored
		for id := range rng.IntN(8) {
			// Small numbers so ties and the exact floor come up often.
			union := 1 + rng.IntN(20)
			c := store.Scored{ID: strconv.Itoa(id + 1), Inter: rng.IntN(union + 1), Union: union}
			cands = append(cands, c)
			rows = append(rows, fmt.Sprintf("%s:%d:%d:true", c.ID, c.Inter, c.Union))
		}
		rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
		args = append(args, strings.Join(rows, ";"))
		var ids []string
		for _, c := range store.SelectRelated(cands) {
			ids = append(ids, c.ID)
		}
		got = append(got, "="+strings.Join(ids, ","))
	}
	want := runSearchLeanModel(t, "Candidates.lean", args)
	if len(want) != len(args) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(args))
	}
	for i := range args {
		if got[i] != want[i] {
			t.Errorf("%q: Go = %s, Lean = %s", args[i], got[i], want[i])
		}
	}
}

func TestJudge_LeanConformance(t *testing.T) {
	var args, got []string
	for _, state := range []string{"pending", "compatible", "conflicts"} {
		for _, verdict := range []string{"compatible", "conflicts", "supersedes", "unsure"} {
			for _, confirmed := range []bool{true, false} {
				ctx := t.Context()
				s := newTestStore(t)
				newID, oldID := pair(t, s)
				req := store.JudgeRequest{ID: newID, OtherID: oldID, Verdict: state}
				if state != "pending" {
					if _, err := s.Judge(ctx, req); err != nil {
						t.Fatal(err)
					}
				}
				req.Verdict, req.Confirmed = verdict, confirmed
				res, err := s.Judge(ctx, req)
				out := "rejected"
				if err == nil {
					out = res.State
				} else {
					mustValidationError(t, err)
				}
				old, gerr := s.GetRow(ctx, oldID)
				if gerr != nil || (old == nil) != (out == "retired") {
					t.Fatalf("%s,%s,%t: outcome %s but predecessor = %v, %v", state, verdict, confirmed, out, old, gerr)
				}
				args = append(args, fmt.Sprintf("%s,%s,%t", state, verdict, confirmed))
				got = append(got, out)
			}
		}
	}
	want := runSearchLeanModel(t, "Judgment.lean", args)
	if len(want) != len(args) {
		t.Fatalf("Lean returned %d results for %d cases", len(want), len(args))
	}
	for i := range args {
		if got[i] != want[i] {
			t.Errorf("%s: Go = %s, Lean = %s", args[i], got[i], want[i])
		}
	}
}
