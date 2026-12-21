package graph

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestNeighborOrdering_ProductionBeforeTestUnderCap pins the ordering hazard
// Tests:true introduces (issue: same-package test callers used to sort ahead
// of cross-package production callers under the pre-existing
// `(s.package != ?)`-only ORDER BY, so at a fixed cap an agent could see ZERO
// production callers and wrongly conclude a signature change is test-only).
// zz.Hub has 2 production callers (zz.Near, same-package; testmod.main,
// cross-package) and 3 same-package test callers added below — 5 total, cap
// smaller than that. Every shown caller under the cap must be a production
// caller.
func TestNeighborOrdering_ProductionBeforeTestUnderCap(t *testing.T) {
	repo := copyFixture(t)
	writeFile(t, filepath.Join(repo, "zz"), "hub_test.go", `package zz

import "testing"

func TestHubA(t *testing.T) { Hub() }
func TestHubB(t *testing.T) { Hub() }
func TestHubC(t *testing.T) { Hub() }
`)

	defer func(n int) { maxNeighbors = n }(maxNeighbors)
	maxNeighbors = 2 // smaller than the 5 total callers (2 production + 3 test)

	m := NewManager(filepath.Join(t.TempDir(), "graphs"))
	t.Cleanup(m.Close)
	resp, err := m.Symbol(context.Background(), SymbolRequest{Repo: repo, Symbol: "zz.Hub", Direction: "up"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Callers) != 2 {
		t.Fatalf("want 2 callers at the cap, got %+v", resp.Callers)
	}
	for _, c := range resp.Callers {
		if strings.HasSuffix(c.File, "_test.go") {
			t.Errorf("test caller %q shown under the cap while a production caller exists: %+v", c.QName, resp.Callers)
		}
	}
	if resp.Callers[0].QName != "zz.Near" {
		t.Errorf("within the production group, same-package proximity must be preserved: got %q first, want zz.Near", resp.Callers[0].QName)
	}
}

// TestCallerSplit_ProductionVsTest pins task 6.3 (spec "Caller counts are
// split production vs. test"): zz.Hub gets 2 production callers (zz.Near,
// testmod.main) and 3 test callers spread across 2 distinct _test.go files —
// CallersInTests counts the CALLERS (3), never the files.
func TestCallerSplit_ProductionVsTest(t *testing.T) {
	repo := copyFixture(t)
	writeFile(t, filepath.Join(repo, "zz"), "hub_test.go", `package zz

import "testing"

func TestHubA(t *testing.T) { Hub() }
func TestHubB(t *testing.T) { Hub() }
`)
	writeFile(t, filepath.Join(repo, "zz"), "hub2_test.go", `package zz

import "testing"

func TestHubC(t *testing.T) { Hub() }
`)

	// The cap fits the production callers exactly, so any test row would hide one.
	defer func(n int) { maxNeighbors = n }(maxNeighbors)
	maxNeighbors = 2
	m := NewManager(filepath.Join(t.TempDir(), "graphs"))
	t.Cleanup(m.Close)
	resp, err := m.Symbol(context.Background(), SymbolRequest{Repo: repo, Symbol: "zz.Hub", Direction: "up"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Callers) != 2 || resp.Truncated || len(resp.TestCallers) != 3 {
		t.Fatalf("callers = %+v (truncated %t), test callers = %+v; want 2 production rows, complete, and 3 tests",
			resp.Callers, resp.Truncated, resp.TestCallers)
	}
	if resp.CallersInTests != 3 {
		t.Errorf("CallersInTests = %d, want 3 (callers, not the 2 files they span)", resp.CallersInTests)
	}
}
