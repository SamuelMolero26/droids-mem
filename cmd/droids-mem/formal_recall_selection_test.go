//go:build lean_conformance

package main

import (
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestRecall_LeanSelection(t *testing.T) {
	const unit = 1 << 51
	const cutoff = 3 * unit / 4
	dyadic := func(ns ...int64) []float64 {
		mags := make([]float64, len(ns))
		for i, n := range ns {
			mags[i] = float64(n) / unit
		}
		return mags
	}

	lists := [][]float64{
		dyadic(),
		dyadic(unit),
		dyadic(0, 0, 0, 0),
		dyadic(unit, cutoff-1, cutoff, cutoff+1, unit),
		dyadic(unit, unit/2, cutoff/2, cutoff/2-1, cutoff/2+1),
		dyadic(unit/2, unit, 0, unit/2, unit/2, unit),
	}
	// Magnitudes whose float64 product lands exactly on the threshold while
	// the exact product is above it: float comparison accepts, exact rejects.
	for _, a := range []float64{61643.6, 23427.6, 49991.1, 13279.9} {
		lists = append(lists, []float64{a, a * recallScoreRate})
		lists = append(lists, []float64{a, math.Nextafter(a*recallScoreRate, math.Inf(1))})
		lists = append(lists, []float64{a, math.Nextafter(a*recallScoreRate, math.Inf(-1))})
	}

	rng := rand.New(rand.NewPCG(20261217, 39))
	for range 96 {
		n := rng.IntN(6)
		mags := make([]float64, n)
		for i := range mags {
			switch rng.IntN(3) {
			case 0:
				mags[i] = float64(rng.Int64N(100000)) / 10
			case 1:
				mags[i] = rng.Float64() * 1000
			default:
				mags[i] = float64(rng.Int64N(1000000)) / 3
			}
		}
		if n > 1 && rng.IntN(2) == 0 {
			// Neighbor the exact cutoff of the first hit.
			j := 1 + rng.IntN(n-1)
			mags[j] = math.Nextafter(mags[0]*recallScoreRate, math.Inf(rng.IntN(2)*2-1))
		}
		lists = append(lists, mags)
	}

	var args, got []string
	for _, mags := range lists {
		scaled := scaleMagnitudes(mags)
		for mask := range 1 << len(mags) {
			eligible := make(map[string]bool)
			var rows []string
			var hits []store.SearchResult
			for i, mag := range mags {
				id := fmt.Sprint(i)
				flag := (mask >> i) & 1
				eligible[id] = flag == 1
				rows = append(rows, fmt.Sprintf("%s,%d", scaled[i], flag))
				hits = append(hits, store.SearchResult{ID: id, Score: -mag})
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

// scaleMagnitudes renders magnitudes as integers over one shared denominator.
// Every float64 denominator is a power of two, so the least common multiple
// is exact and the ratios the Lean model compares are preserved.
func scaleMagnitudes(mags []float64) []string {
	rats := make([]*big.Rat, len(mags))
	common := big.NewInt(1)
	for i, mag := range mags {
		rats[i] = new(big.Rat).SetFloat64(mag)
		if rats[i] == nil {
			panic("non-finite magnitude in selection conformance case")
		}
		common.Mul(common, new(big.Int).Quo(rats[i].Denom(), new(big.Int).GCD(nil, nil, common, rats[i].Denom())))
	}
	scaled := make([]string, len(mags))
	for i, r := range rats {
		scaled[i] = new(big.Int).Mul(r.Num(), new(big.Int).Quo(common, r.Denom())).String()
	}
	return scaled
}
