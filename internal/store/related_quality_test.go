package store_test

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Labelled pairs in several languages. Scoring must be judged on these, never
// on one user's database. related_heldout.jsonl is a check: do not tune on it.
// The bars hold per language so an English-only change cannot pass.
func TestRelated_LabelledLanguages(t *testing.T) {
	for _, set := range []string{"related_tuning", "related_heldout"} {
		f, err := os.Open("testdata/" + set + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		found, related, noise := map[string]int{}, map[string]int{}, 0
		var missed []string
		for sc := bufio.NewScanner(f); sc.Scan(); {
			var row struct {
				Lang, A, B string
				Related    bool
			}
			if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
				t.Fatal(err)
			}
			s := newTestStore(t)
			save := func(claim string) int {
				title, learned, ok := strings.Cut(claim, ". ")
				if !ok {
					title, learned, ok = strings.Cut(claim, "。")
				}
				if !ok {
					t.Fatalf("claim has no title: %q", claim)
				}
				return len(mustSave(t, s, userRule(title, learned)).Related)
			}
			save(row.A)
			hit := save(row.B) > 0
			switch {
			case row.Related:
				related[row.Lang]++
				if hit {
					found[row.Lang]++
				} else {
					missed = append(missed, row.A+" | "+row.B)
				}
			case hit:
				noise++
			}
		}
		total, hits := 0, 0
		for lang, n := range related {
			total, hits = total+n, hits+found[lang]
			if 3*found[lang] < 2*n {
				t.Errorf("%s: %s found %d/%d related pairs", set, lang, found[lang], n)
			}
		}
		t.Logf("%s: found %d/%d, unrelated suggested %d, missed %q", set, hits, total, noise, missed)
		if total != 24 || hits < 22 || noise > 4 {
			t.Errorf("%s: found %d/%d (want >= 22/24), noise %d (want <= 4)", set, hits, total, noise)
		}
	}
}
