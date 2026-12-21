//go:build lean_conformance

package graph

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// callerCase is one call graph over symbols 0..len(symbols)-1. A symbol is P or
// T (in a test file), then s or o (same or other package as the others).
type callerCase struct {
	start, depth, limit int
	symbols             []string
	edges               [][2]int
}

func (c callerCase) arg() string {
	edges := make([]string, len(c.edges))
	for i, e := range c.edges {
		edges[i] = fmt.Sprintf("%d-%d", e[0], e[1])
	}
	return fmt.Sprintf("%d:%d:%d:%s:%s", c.start, c.depth, c.limit, strings.Join(c.symbols, ","), strings.Join(edges, ","))
}

// callerCases covers every graph on three symbols, then random larger ones.
func callerCases() []callerCase {
	var cases []callerCase
	for mask := range 1 << 9 {
		var edges [][2]int
		for bit := range 9 {
			if mask>>bit&1 == 1 {
				edges = append(edges, [2]int{bit / 3, bit % 3})
			}
		}
		for tests := range 1 << 3 {
			symbols := make([]string, 3)
			for i := range symbols {
				symbols[i] = string("PT"[tests>>i&1]) + "s"
			}
			cases = append(cases, callerCase{0, 1 + mask%3, 1 + tests%3, symbols, edges})
		}
	}
	rng := rand.New(rand.NewPCG(20261221, 267))
	for range 400 {
		symbols := make([]string, 4+rng.IntN(9))
		for i := range symbols {
			symbols[i] = string("PPT"[rng.IntN(3)]) + string("so"[rng.IntN(2)])
		}
		seen := map[[2]int]bool{}
		var edges [][2]int
		for range rng.IntN(3 * len(symbols)) {
			if e := [2]int{rng.IntN(len(symbols)), rng.IntN(len(symbols))}; !seen[e] {
				seen[e] = true
				edges = append(edges, e)
			}
		}
		cases = append(cases, callerCase{rng.IntN(len(symbols)), 1 + rng.IntN(maxDepth), 1 + rng.IntN(8), symbols, edges})
	}
	return cases
}

func TestGraph_LeanCallers(t *testing.T) {
	defer func(n int) { maxNeighbors = n }(maxNeighbors)
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // each :memory: connection is its own database
	exec1 := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec1(schema)

	number := func(n Neighbor) string {
		id, err := strconv.Atoi(n.QName[1:])
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Itoa(id)
	}
	cases := callerCases()
	args := make([]string, len(cases))
	got := make([]string, len(cases))
	for i, c := range cases {
		args[i] = c.arg()
		exec1(`BEGIN; DELETE FROM edges; DELETE FROM symbols`)
		for id, s := range c.symbols {
			file, pkg := "f.go", "same"
			if s[0] == 'T' {
				file = "f_test.go"
			}
			if s[1] == 'o' {
				pkg = "other"
			}
			q := fmt.Sprintf("s%02d", id)
			exec1(`INSERT INTO symbols (id, qname, name, kind, package, file, line, exported, signature)
				VALUES (?, ?, ?, 'func', ?, ?, 1, 1, '')`, id+1, q, q, pkg, file)
		}
		for _, e := range c.edges {
			exec1(`INSERT INTO edges (caller, callee) VALUES (?, ?)`, e[0]+1, e[1]+1)
		}
		exec1(`COMMIT`)

		maxNeighbors = c.limit
		file := "f.go"
		if c.symbols[c.start][0] == 'T' {
			file = "f_test.go"
		}
		rows, tests, truncated, err := callers(ctx, db, int64(c.start+1), c.depth, "same", file)
		if err != nil {
			t.Fatal(err)
		}
		transitive, err := transitiveCallers(ctx, db, int64(c.start+1))
		if err != nil {
			t.Fatal(err)
		}
		shown, apart := make([]string, len(rows)), make([]string, len(tests))
		for j, r := range rows {
			shown[j] = fmt.Sprintf("%s@%d", number(r), r.Depth)
		}
		for j, r := range tests {
			apart[j] = number(r)
		}
		got[i] = fmt.Sprintf("%s|%t|%s|%d", strings.Join(shown, ","), truncated, strings.Join(apart, ","), transitive)
	}

	spec := filepath.Join("..", "..", "formal", "lean", "CallerWalk.lean")
	out, err := exec.CommandContext(ctx, "lean", append([]string{"--run", spec}, args...)...).CombinedOutput() // #nosec G204 -- fixed binary and spec path
	if err != nil {
		t.Fatalf("lean: %v\n%s", err, out)
	}
	want := strings.Fields(string(out))
	if len(want) != len(cases) {
		t.Fatalf("lean answered %d of %d cases", len(want), len(cases))
	}
	mismatches := 0
	for i := range cases {
		if got[i] != want[i] {
			if mismatches++; mismatches <= 3 {
				t.Errorf("callers of %q: Go %s, Lean %s", args[i], got[i], want[i])
			}
		}
	}
	t.Logf("%d cases compared, %d mismatches", len(cases), mismatches)
}
