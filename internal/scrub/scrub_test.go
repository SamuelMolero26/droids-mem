package scrub

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// cutMarker is stripped from fixture inputs/expectations at load time.
// Fixtures embed it mid-token (e.g. "ghp_[CUT]FIXTURE...") so the at-rest
// YAML never contains a string matching any secret scanner's token shape.
const cutMarker = "[CUT]"

type scrubCase struct {
	Name     string         `yaml:"name"`
	Category string         `yaml:"category"`
	Input    string         `yaml:"input"`
	Expected string         `yaml:"expected"`
	Counts   map[string]int `yaml:"counts"`
}

type scrubCorpus struct {
	Cases []scrubCase `yaml:"cases"`
}

func loadCorpus(t *testing.T) scrubCorpus {
	t.Helper()
	path := filepath.Join("testdata", "scrub", "corpus.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	var c scrubCorpus
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatalf("parse corpus: %v", err)
	}
	if len(c.Cases) == 0 {
		t.Fatal("corpus has no cases")
	}
	// Strip the [CUT] defang marker (see cutMarker): the
	// at-rest YAML breaks every token shape so secret scanners stay quiet;
	// the test exercises the reassembled real shape.
	for i := range c.Cases {
		c.Cases[i].Input = strings.ReplaceAll(c.Cases[i].Input, cutMarker, "")
		c.Cases[i].Expected = strings.ReplaceAll(c.Cases[i].Expected, cutMarker, "")
	}
	return c
}

// TestScrub is the canonical table-driven test for the scrub engine. Each
// subtest is named `<category>/<case_name>` so filters like
// `go test -run TestScrub/negative` sweep just false-positive coverage.
func TestScrub(t *testing.T) {
	corpus := loadCorpus(t)
	for _, tc := range corpus.Cases {
		t.Run(tc.Category+"/"+tc.Name, func(t *testing.T) {
			got, report := Scrub(tc.Input)
			if got != tc.Expected {
				t.Errorf("output mismatch\n  input:    %q\n  expected: %q\n  got:      %q",
					tc.Input, tc.Expected, got)
			}
			wantCounts := tc.Counts
			if wantCounts == nil {
				wantCounts = map[string]int{}
			}
			gotCounts := report.PerPatternCounts
			if gotCounts == nil {
				gotCounts = map[string]int{}
			}
			if !reflect.DeepEqual(gotCounts, wantCounts) {
				t.Errorf("per_pattern_counts mismatch\n  expected: %v\n  got:      %v", wantCounts, gotCounts)
			}
			wantTotal := 0
			for _, n := range wantCounts {
				wantTotal += n
			}
			if report.RedactionCount != wantTotal {
				t.Errorf("redaction_count = %d, want %d", report.RedactionCount, wantTotal)
			}
			if report.PatternVersion != Version {
				t.Errorf("pattern_version = %d, want %d", report.PatternVersion, Version)
			}
		})
	}
}

// TestSpecHashPinsVersion forces a Version bump on any spec.yaml edit: the
// pinned hash changes whenever the file changes, and the failure message
// tells the editor what to do. This replaces the old "NEVER reorder without
// bumping ScrubPatternVersion" comment with an enforced invariant.
func TestSpecHashPinsVersion(t *testing.T) {
	const pinnedVersion = 4
	const pinnedHash = "13e3af65eb55dd77ae8ee158bb225d42a4ccdaf884a1c5ff9b582b66a4836069"

	sum := sha256.Sum256(specYAML)
	got := hex.EncodeToString(sum[:])
	if Version != pinnedVersion || got != pinnedHash {
		t.Fatalf("spec.yaml changed (version=%d hash=%s).\n"+
			"If this edit alters detector behavior: bump `version` in spec.yaml.\n"+
			"Then update pinnedVersion + pinnedHash in this test.", Version, got)
	}
}

func TestScrub_EmptyString(t *testing.T) {
	got, report := Scrub("")
	if got != "" {
		t.Errorf("empty input mutated to %q", got)
	}
	if report.RedactionCount != 0 {
		t.Errorf("redaction_count = %d, want 0", report.RedactionCount)
	}
	if report.PatternVersion != Version {
		t.Errorf("pattern_version = %d, want %d", report.PatternVersion, Version)
	}
}

func TestScrub_OverlapLongerWins(t *testing.T) {
	// sk-ant-* matches both anthropic_key and openai_key. Anthropic regex
	// consumes more chars, so longer-wins rule must pick it.
	input := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXY"
	got, report := Scrub(input)
	if got != "[ANTHROPIC_KEY]" {
		t.Errorf("expected anthropic to win, got %q", got)
	}
	if report.PerPatternCounts["anthropic_key"] != 1 {
		t.Errorf("anthropic_key count = %d, want 1", report.PerPatternCounts["anthropic_key"])
	}
	if _, openAIFired := report.PerPatternCounts["openai_key"]; openAIFired {
		t.Errorf("openai_key should not fire when anthropic_key wins")
	}
}

// TestScrub_ProviderWinsTieInsideAssignment pins the declaration-order tie:
// when an assignment value IS a provider token, both detectors target the
// same span and the provider (declared earlier) must win, keeping the more
// informative redaction token.
func TestScrub_ProviderWinsTieInsideAssignment(t *testing.T) {
	input := `api_key = "sk-ant-` + `api03-abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXY"`
	got, report := Scrub(input)
	if got != `api_key = "[ANTHROPIC_KEY]"` {
		t.Errorf("got %q", got)
	}
	if report.PerPatternCounts["assignment_secret"] != 0 && report.PerPatternCounts["anthropic_key"] != 1 {
		t.Errorf("counts = %v, want anthropic_key only", report.PerPatternCounts)
	}
}

func TestShannonEntropy(t *testing.T) {
	cases := []struct {
		in       string
		min, max float64
	}{
		{"", 0, 0},
		{"aaaaaaaa", 0, 0},               // single symbol → 0 bits
		{"changeme", 2.5, 3.0},           // placeholder prose, below 3.5 gate
		{"x7Kp9q2mNv8wLz4r", 3.99, 4.01}, // 16 distinct chars → exactly 4 bits
		{"abcdefghijklmnop", 3.99, 4.01}, // same — distinct count drives it
	}
	for _, tc := range cases {
		got := shannonBitsPerChar(tc.in)
		if got < tc.min || got > tc.max {
			t.Errorf("entropy(%q) = %f, want [%f, %f]", tc.in, got, tc.min, tc.max)
		}
	}
}

// BenchmarkScrub10KB_NoMatches is the typical-case benchmark — distilled
// lesson bodies rarely contain secrets. Target: p95 < 500 µs per v1.0 plan.
//
// Run: go test ./internal/scrub -bench=BenchmarkScrub -benchmem -run=^$
func BenchmarkScrub10KB_NoMatches(b *testing.B) {
	body := buildPlainBody(10 * 1024)
	b.SetBytes(int64(len(body)))
	// b.Loop over b.N: the results are discarded, and b.Loop guarantees the
	// body is not optimised away. It also manages the timer, so no ResetTimer.
	for b.Loop() {
		_, _ = Scrub(body)
	}
}

// BenchmarkScrub10KB_Sparse models a realistic lesson body — 10 KB of prose
// with ~3 secrets total. This is what the 500 µs p95 target is measured
// against in production.
func BenchmarkScrub10KB_Sparse(b *testing.B) {
	body := buildSparseBody(10 * 1024)
	b.SetBytes(int64(len(body)))
	// b.Loop over b.N: the results are discarded, and b.Loop guarantees the
	// body is not optimised away. It also manages the timer, so no ResetTimer.
	for b.Loop() {
		_, _ = Scrub(body)
	}
}

// BenchmarkScrub10KB_Dense is the pathological stress case — every ~270 chars
// holds a secret-shape token. Not realistic for distilled lessons but
// useful for catching regression in the regex sweep or overlap resolver.
func BenchmarkScrub10KB_Dense(b *testing.B) {
	body := buildDenseBody()
	b.SetBytes(int64(len(body)))
	// b.Loop over b.N: the results are discarded, and b.Loop guarantees the
	// body is not optimised away. It also manages the timer, so no ResetTimer.
	for b.Loop() {
		_, _ = Scrub(body)
	}
}

func buildPlainBody(size int) string {
	chunk := "Normal prose with no patterns. Just words and sentences here. "
	var out []byte
	for len(out) < size {
		out = append(out, chunk...)
	}
	return string(out[:size])
}

// buildSparseBody constructs ~size bytes of plain prose with exactly three
// secrets sprinkled in. Mirrors the realistic case where the agent quotes
// one error context and one config blob.
func buildSparseBody(size int) string {
	prefix := "Lesson learned: the credential ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB " +
		"leaked into logs from host 192.168.1.42 and was reported to alice@example.com. "
	suffix := buildPlainBody(size - len(prefix))
	return prefix + suffix
}

// buildDenseBody constructs ~10 KB of mixed lesson-style prose sprinkled
// with secrets every ~270 chars. Stress case for the regex sweep.
func buildDenseBody() string {
	chunk := "lesson body text describes API behavior. " +
		"observed ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB and AKIAIOSFODNN7EXAMPLE. " +
		"reach out to alice@example.com or 192.168.1.1 next iteration. " +
		"normal sentences pad the rest of this corpus body so the scrub engine " +
		"sees realistic prose-to-secret ratios across the full 10 KB span. "
	var out []byte
	for len(out) < 10*1024 {
		out = append(out, chunk...)
	}
	return string(out[:10*1024])
}
