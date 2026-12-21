package graph

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/samuelmolero26/droids-mem/internal/toon"
)

// TOON rendering of graph responses (ADR-0027). The code-graph surface answers
// in TOON instead of JSON: neighbor arrays are uniform signature stubs, the
// ideal tabular case, and hub queries (many callers) shed ~30% of their tokens.
// Both the CLI (`graph symbol`/`graph package`) and the MCP tools share this
// one encoder, so the two surfaces never drift.
//
// The render is hybrid, not a pure TOON document: scalars are `key: value`
// lines, uniform arrays are TOON tables, and the multiline `source` body is a
// fenced code block, tagged with the symbol's own language — an agent reads
// real source, not a \n-escaped string, which is both fewer tokens and more
// readable than the old JSON.

// RenderSymbol encodes a symbol-anchored response.
func RenderSymbol(r *SymbolResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "repo: %s\n", r.Repo)
	writeFreshness(&b, r.Freshness)

	if r.Symbol != nil {
		s := r.Symbol
		fmt.Fprintf(&b, "symbol: %s  %s  %s\n", s.QName, s.Kind, loc(s.File, s.Line))
		fmt.Fprintf(&b, "signature: %s\n", s.Signature)
		if s.Doc != "" {
			fmt.Fprintf(&b, "doc: %s\n", s.Doc)
		}
		if s.Source != "" {
			fmt.Fprintf(&b, "source:\n%s\n", fence(s.Source, s.File))
		}
	}

	writeNeighbors(&b, "callers", r.Callers)
	writeNeighbors(&b, "callees", r.Callees)
	writeNeighbors(&b, "path", r.Path)
	writeNeighbors(&b, "matches", r.Matches)
	writeNeighbors(&b, "implementers", r.Implementers)
	writeNeighbors(&b, "satisfies", r.Satisfies)
	writeNavigationDestinations(&b, r.Destinations)
	writeUnresolvedNavigationDestinations(&b, r.UnresolvedDestinations)

	// Caller-fidelity splits (issue #48/#49, decision 7a/2 amended): response-
	// level only — no per-row test/dispatch field exists on Neighbor.
	if r.CallersInTests > 0 {
		fmt.Fprintf(&b, "callers_in_tests: %d%s\n", r.CallersInTests, testFiles(r.TestCallers))
	}
	if r.CallersViaInterface > 0 {
		fmt.Fprintf(&b, "callers_via_interface: %d\n", r.CallersViaInterface)
	}
	if r.Carried {
		b.WriteString("carried: true\n")
	}
	if r.Changed {
		b.WriteString("changed: true\n")
	}

	// True neighbor counts behind a capped list. Set only on truncation
	// (query.go), so a zero here means "not truncated" and stays unprinted —
	// this is the field truncatedHint's "see *_total" points at.
	if r.CallersTotal > 0 {
		fmt.Fprintf(&b, "callers_total: %d\n", r.CallersTotal)
	}
	if r.CalleesTotal > 0 {
		fmt.Fprintf(&b, "callees_total: %d\n", r.CalleesTotal)
	}

	if r.TransitiveCallers != nil {
		fmt.Fprintf(&b, "transitive_callers: %d\n", *r.TransitiveCallers)
	}
	// Emitted even at 0 (definitive: a repo interface nobody implements), and
	// when it exceeds the shown implementers count the list was capped.
	if r.ImplementersTotal != nil {
		fmt.Fprintf(&b, "implementers_total: %d\n", *r.ImplementersTotal)
	}
	if r.Truncated {
		b.WriteString("truncated: true\n")
	}
	if r.Hint != "" {
		fmt.Fprintf(&b, "hint: %s\n", r.Hint)
	}
	return strings.TrimRight(b.String(), "\n")
}

func writeNavigationDestinations(b *strings.Builder, destinations []NavigationDestination) {
	if len(destinations) == 0 {
		return
	}
	keys := []string{"operation", "evidence", "certainty", "raw", "destination", "route", "target_file", "target_qname", "loc"}
	b.WriteString(toon.Header("destinations", len(destinations), keys))
	for _, destination := range destinations {
		b.WriteString(toon.Row(
			destination.Operation,
			destination.Evidence,
			destination.Certainty,
			destination.RawDestination,
			destination.Destination,
			destination.Route,
			destination.TargetFile,
			destination.TargetQName,
			loc(destination.File, destination.Line),
		))
	}
}

func writeUnresolvedNavigationDestinations(
	b *strings.Builder,
	destinations []UnresolvedNavigationDestination,
) {
	if len(destinations) == 0 {
		return
	}
	keys := []string{"operation", "evidence", "raw", "destination", "reason", "loc"}
	b.WriteString(toon.Header("unresolved_destinations", len(destinations), keys))
	for _, destination := range destinations {
		b.WriteString(toon.Row(
			destination.Operation,
			destination.Evidence,
			destination.RawDestination,
			destination.Destination,
			destination.Reason,
			loc(destination.File, destination.Line),
		))
	}
}

// RenderPackage encodes a scope-anchored (package surface) response.
func RenderPackage(r *PackageResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "repo: %s\n", r.Repo)
	writeFreshness(&b, r.Freshness)
	fmt.Fprintf(&b, "package: %s\n", r.Package)

	if len(r.Symbols) > 0 {
		keys := []string{"qname", "kind", "signature", "doc", "loc"}
		b.WriteString(toon.Header("symbols", len(r.Symbols), keys))
		for _, s := range r.Symbols {
			b.WriteString(toon.Row(s.QName, s.Kind, s.Signature, s.Doc, rowLoc(s.File, s.Line, s.Changed)))
		}
	} else {
		b.WriteString("symbols: none\n")
	}

	fmt.Fprintf(&b, "unexported: %d\n", r.Unexported)
	// Test declarations are a count, never rows — they are indexed and still
	// reachable by name via graph_symbol.
	if r.Tests > 0 {
		fmt.Fprintf(&b, "tests: %d\n", r.Tests)
	}
	if r.Truncated {
		b.WriteString("truncated: true\n")
		if r.SymbolsTotal > 0 {
			fmt.Fprintf(&b, "symbols_total: %d\n", r.SymbolsTotal)
		}
	}
	if len(r.Areas) > 0 {
		b.WriteString(toon.Header("areas", len(r.Areas), []string{"path", "files"}))
		for _, area := range r.Areas {
			b.WriteString(toon.Row(area.Path, strconv.Itoa(area.Files)))
		}
		if r.AreasTotal > 0 {
			fmt.Fprintf(&b, "areas_total: %d\n", r.AreasTotal)
		}
	}
	if r.Hint != "" {
		fmt.Fprintf(&b, "hint: %s\n", r.Hint)
	}
	return strings.TrimRight(b.String(), "\n")
}

// writeFreshness emits a freshness line only when the graph is stale, has
// changed files, is being rebuilt, or carries forward units — absence means
// fully fresh, so the common path costs zero tokens.
//
// STALE means the current source failed to build (graph.go's Freshness doc);
// a benign pending rebuild is only changed_files + REBUILDING.
func writeFreshness(b *strings.Builder, f Freshness) {
	var msgs []string
	if f.Stale {
		msg := "STALE (current source failed to build; serving last good index"
		if f.IndexError != "" {
			msg += ": " + f.IndexError
		}
		msgs = append(msgs, msg+")")
	}
	if len(f.ChangedFiles) > 0 {
		msgs = append(msgs, fmt.Sprintf("changed_files[%d of %d]: %s",
			len(f.ChangedFiles), f.ChangedFilesTotal, strings.Join(f.ChangedFiles, ", ")))
	}
	if f.Rebuilding {
		msgs = append(msgs, "REBUILDING")
	}
	// Only surfaced when NOT stale: a stale graph's failure state is already
	// distinguishable via IndexError above, and showing this alongside a
	// failure would misleadingly imply the CURRENT (failed) build is the one
	// that was empty-but-healthy, when it is really a leftover from the last
	// good build.
	if !f.Stale {
		switch f.EmptyReason {
		case "no_indexable_symbols":
			msgs = append(msgs, "no indexable symbols found")
		case "go_tier_suppressed_majority_broken":
			msgs = append(msgs, "Go tier suppressed (majority of packages broken); showing mapper-tier symbols only")
		}
	}
	if len(f.StaleUnits) > 0 {
		// "[N of M]" already says the list is capped and how much it hides;
		// those packages ride on carried-forward edges from the previous build.
		msgs = append(msgs, fmt.Sprintf("stale_units[%d of %d]: %s (edges carried from the previous build; verify in source)",
			len(f.StaleUnits), f.StaleUnitsTotal, strings.Join(f.StaleUnits, ", ")))
	}
	// fanout_capped is a build-level partiality fact like stale_units above,
	// not a staleness signal — shown regardless of Stale (design D5/D6).
	if f.FanoutCapped > 0 {
		msgs = append(msgs, fmt.Sprintf("fanout_capped: %d (callsite(s) truncated at the repo-wide resolution cap)", f.FanoutCapped))
	}
	// Mapper-tier only, and it names the CONSEQUENCE, not just the count: an
	// agent reading "12 files skipped" cannot infer that its caller numbers are
	// low, which is the one thing that changes what it should do next. The Go
	// tier never sets this — its test declarations ARE indexed (see
	// PackageResponse.Tests for that half of the story).
	if f.TestsSkipped > 0 {
		msgs = append(msgs, fmt.Sprintf("tests_skipped: %d test file(s) not indexed, so caller counts understate", f.TestsSkipped))
	}
	if len(msgs) == 0 {
		return
	}
	fmt.Fprintf(b, "freshness: %s\n", strings.Join(msgs, "; "))
}

func writeNeighbors(b *strings.Builder, name string, ns []Neighbor) {
	if len(ns) == 0 {
		return
	}
	keys := []string{"qname", "signature", "loc", "depth"}
	b.WriteString(toon.Header(name, len(ns), keys))
	for _, n := range ns {
		b.WriteString(toon.Row(n.QName, n.Signature, rowLoc(n.File, n.Line, n.Changed), strconv.Itoa(n.Depth)))
	}
}

func loc(file string, line int) string {
	return file + ":" + strconv.Itoa(line)
}

// rowLoc is loc plus a marker on a row whose file changed since indexing —
// a marker, not a column, so unchanged rows cost nothing.
func rowLoc(file string, line int, changed bool) string {
	if changed {
		return loc(file, line) + " (changed)"
	}
	return loc(file, line)
}

func shortName(qname string) string { return qname[strings.LastIndexAny(qname, ".:")+1:] }

// maxNamedTests is how many test callers are named; more are counted per file.
const maxNamedTests = 10

// testFiles groups test callers by file, which is what a caller edits or runs.
func testFiles(tests []Neighbor) string {
	if len(tests) == 0 {
		return ""
	}
	var files []string
	names := map[string][]string{}
	for _, t := range tests {
		if _, ok := names[t.File]; !ok {
			files = append(files, t.File)
		}
		names[t.File] = append(names[t.File], shortName(t.QName))
	}
	for i, f := range files {
		if len(tests) <= maxNamedTests {
			files[i] = f + " " + strings.Join(names[f], " ")
		} else {
			files[i] = f + " " + strconv.Itoa(len(names[f]))
		}
	}
	return " (" + strings.Join(files, ", ") + ")"
}

// fenceTag names the code-fence language for a symbol's source file, reusing
// the indexer's own detection and allowlist so the tag can never claim a
// language the graph did not parse. Go is answered directly: the semantic tier
// owns it, so it is deliberately absent from mapperLanguages (ADR-0034
// decision 8). Unknown extension: untagged fence, never a wrong one.
func fenceTag(file string) string {
	if filepath.Ext(file) == ".go" {
		return "go"
	}
	if e := grammars.DetectLanguage(filepath.Base(file)); e != nil && mapperLanguages[e.Name] {
		return e.Name
	}
	return ""
}

// fence wraps a source body in a code block tagged with the file's language.
// The fence length adapts to the longest backtick run inside the body (Go
// raw-string literals contain backticks, and so do JS/TS template literals),
// so a body containing one still closes cleanly instead of terminating the
// fence early.
func fence(src, file string) string {
	longest, run := 0, 0
	for _, c := range src {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	ticks := strings.Repeat("`", max(3, longest+1))
	return ticks + fenceTag(file) + "\n" + src + "\n" + ticks
}
