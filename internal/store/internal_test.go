package store

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/db"
	_ "modernc.org/sqlite"
	"strings"
	"testing"
	"unicode/utf8"
)

// --- merged from doctor_test.go ---

func TestGrowthWarnings_UnderThresholds(t *testing.T) {
	if w := growthWarnings(1024, 100); w != nil {
		t.Errorf("expected no warnings, got %v", w)
	}
	// exactly at threshold is still fine — warnings fire strictly above
	if w := growthWarnings(warnDBSizeBytes, warnRowCount); w != nil {
		t.Errorf("expected no warnings at exact thresholds, got %v", w)
	}
}

func TestGrowthWarnings_BothOver(t *testing.T) {
	if w := growthWarnings(warnDBSizeBytes+1, warnRowCount+1); len(w) != 2 {
		t.Fatalf("warnings = %d, want 2", len(w))
	}
}

// TestDoctor_WarnsOnOversizedPayloads covers rows that bypassed the combined
// cap (pre-cap saves, shared-pool imports). The multi-byte row is under the cap
// in characters but over it in bytes, so the count must measure bytes.
func TestDoctor_WarnsOnOversizedPayloads(t *testing.T) {
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.Init(conn); err != nil {
		t.Fatalf("init schema: %v", err)
	}
	for i, learned := range []string{
		"short lesson",
		strings.Repeat("世", 2100), // 2100 chars, 6300 bytes
	} {
		if _, err := conn.Exec(`
			INSERT INTO memories
				(id, session_id, task_type, kind, title, what, learned, tags, fingerprint,
				 created_at, updated_at, scope, scrub_pattern_version, origin, authored_at)
			VALUES (?, 'sess_doctor', 'doctor', 'task_pattern', ?, 'context', ?, '', ?, 1, 1, 'personal', 1, 'manual', 1)
		`, fmt.Sprintf("mem_%026d", i), fmt.Sprintf("row %d", i), learned, fmt.Sprintf("%064x", i+1)); err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}

	rep, err := New(conn).Doctor(context.Background(), "")
	if err != nil {
		t.Fatalf("doctor: %v", err)
	}
	if len(rep.Warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly the oversized-payload warning", rep.Warnings)
	}
	want := fmt.Sprintf("1 memories exceed the %d-byte payload cap", MaxMemoryPayloadBytes)
	if !strings.Contains(rep.Warnings[0], want) || !strings.Contains(rep.Warnings[0], "--supersedes") {
		t.Errorf("warning = %q, want %q and a --supersedes hint", rep.Warnings[0], want)
	}
}

// --- merged from search_internal_test.go ---

// TestDedupeTokens_SplitsPunctuationLikeFTS pins that punctuation splits
// tokens (replaced with " ", not ""). Every FTS query builder (ftsOrQuery)
// consumes dedupeTokens terms; a qualified name collapsing into one token
// would never match what FTS5's unicode61 tokenizer indexed as two.
func TestDedupeTokens_SplitsPunctuationLikeFTS(t *testing.T) {
	t.Run("splits_punctuation_like_fts", func(t *testing.T) {
		got, _ := dedupeTokens("store.Save failed on mem_save.Error")

		want := map[string]bool{"store": true, "save": true, "failed": true, "mem_save": true, "error": true}
		for _, term := range got {
			if !want[term] {
				t.Errorf("unexpected term %q in %v", term, got)
			}
			delete(want, term)
		}
		for term := range want {
			t.Errorf("missing term %q in %v", term, got)
		}
	})
}

// TestTokenSet_AgreesWithDedupeTokens guards the fold itself: both helpers now
// project one normalization sweep, so the set must hold exactly the slice's
// terms. Divergence here means someone reintroduced a second sweep.
func TestTokenSet_AgreesWithDedupeTokens(t *testing.T) {
	t.Run("token_set_agrees_with_search_terms", func(t *testing.T) {
		const body = "Fixed the N+1 query in UserList; see store.Search and mem_context."

		terms, _ := dedupeTokens(body)
		set := tokenSet(body)

		if len(terms) != len(set) {
			t.Fatalf("dedupeTokens has %d terms, tokenSet has %d: %v vs %v", len(terms), len(set), terms, set)
		}
		for _, term := range terms {
			if _, ok := set[term]; !ok {
				t.Errorf("term %q missing from tokenSet", term)
			}
		}
	})
}

func TestSnippet_UTF8Safe(t *testing.T) {
	cases := []struct {
		name string
		in   string
		n    int
	}{
		{"cjk_truncate", strings.Repeat("中文", 100), 50},
		{"emoji_truncate", strings.Repeat("🔥", 100), 30},
		{"accented_truncate", strings.Repeat("café ", 80), 40},
		{"mixed_truncate", "hello 中文 🔥 café " + strings.Repeat("x", 200), 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := snippet(tc.in, tc.n)
			if !utf8.ValidString(got) {
				t.Errorf("snippet produced invalid UTF-8: %q", got)
			}
			runeCount := utf8.RuneCountInString(strings.TrimSuffix(got, "…"))
			if runeCount > tc.n {
				t.Errorf("rune count %d exceeds budget %d (out=%q)", runeCount, tc.n, got)
			}
		})
	}
}

// Words are letters in any script, not just ASCII.
func TestTokenOverlap_NonASCII(t *testing.T) {
	for _, q := range []string{"función según módulo", "всегда используйте табы"} {
		if got := TokenOverlap(q, q); got != 1 {
			t.Errorf("TokenOverlap(%q) = %v, want 1", q, got)
		}
		if terms, _ := dedupeTokens(q); len(terms) != 3 {
			t.Errorf("terms of %q = %q, want 3 whole words", q, terms)
		}
	}
}

// --- merged from export_test.go ---

type Scored = scored

var SelectRelated = selectRelated
