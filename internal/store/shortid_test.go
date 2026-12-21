package store_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestShortenIDs(t *testing.T) {
	const id = "mem_01KZMHHCANSWE46PPJRAKR941M"
	for in, want := range map[string]string{
		`{"id":"` + id + `","conflicts_with":["` + id + `"]}`: `{"id":"rakr941m","conflicts_with":["rakr941m"]}`,
		`{"learned":"see ` + id + ` or \"` + id + `\""}`:      `{"learned":"see ` + id + ` or \"` + id + `\""}`, // authored text is never rewritten
		`{"session_id":"sess_01KZMHHCANSWE46PPJRAKR941M"}`:    `{"session_id":"sess_01KZMHHCANSWE46PPJRAKR941M"}`,
	} {
		if got := string(store.ShortenIDs([]byte(in))); got != want {
			t.Errorf("ShortenIDs(%s)\n got %s\nwant %s", in, got, want)
		}
	}
}

// Every agent operation that takes an id accepts the short form, and a short id
// never reaches another project or guesses between two rows.
func TestShortID_ResolvesWhereAgentsPassIDs(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	save := func(project, title, learned string) string {
		t.Helper()
		r := userRule(title, learned)
		r.TaskType = project
		m, err := s.Save(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	one := save("billing", "Indentation", "Use tabs not spaces")
	two := save("billing", "Indentation", "Use spaces not tabs")
	foreign := save("inventory", "Database", "Use PostgreSQL")
	agent := s.ForProject("billing")

	short := store.ShortID(one)
	if len(short) != 8 {
		t.Fatalf("ShortID(%s) = %q, want 8 characters", one, short)
	}
	for _, form := range []string{one, short, strings.ToUpper(short), "mem_" + short, " " + short + " "} {
		if m, err := agent.Get(ctx, form); err != nil || m == nil || m.ID != one {
			t.Errorf("Get(%q) = %+v, %v; want %s", form, m, err, one)
		}
	}
	if m, err := agent.Get(ctx, store.ShortID(foreign)); err != nil || m != nil {
		t.Errorf("short id crossed projects: %+v, %v", m, err)
	}
	if _, err := agent.Judge(ctx, store.JudgeRequest{ID: store.ShortID(two), OtherID: short, Verdict: "conflicts"}); err != nil {
		t.Errorf("judge with short ids: %v", err)
	}

	fix := userRule("Indentation settled", "Use gofmt")
	fix.TaskType, fix.Supersedes = "billing", short
	if r, err := agent.Save(ctx, fix); err != nil || r.Superseded != one {
		t.Errorf("supersede by short id = %+v, %v; want %s replaced", r, err, one)
	}

	// Two rows ending alike: refuse and name both, never pick one.
	twin := two[:21] + "0" + two[22:]
	if twin == two {
		twin = two[:21] + "1" + two[22:]
	}
	if _, err := s.DB().Exec(`UPDATE memories SET id = ? WHERE task_type = 'billing' AND id <> ?`, twin, two); err != nil {
		t.Fatal(err)
	}
	_, err := agent.Get(ctx, store.ShortID(two))
	ve, ok := errors.AsType[*store.ValidationError](err)
	if !ok || !strings.Contains(ve.Suggestion, two) || !strings.Contains(ve.Suggestion, twin) {
		t.Errorf("ambiguous short id: %v, want both full ids", err)
	}
	if m, err := agent.Get(ctx, two); err != nil || m == nil || m.ID != two {
		t.Errorf("full id must still work: %+v, %v", m, err)
	}
}
