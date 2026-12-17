package main

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestRecallTermsPreserveRequestAroundLongPrompt(t *testing.T) {
	var words []string
	for i := range 80 {
		words = append(words, fmt.Sprintf("word%d", i))
		if i == 39 {
			words = append(words, "(#232)")
		}
	}
	terms, issues := recallTerms(strings.Join(words, " "))
	if len(terms) != recallTermLimit || terms[0] != "word0" || terms[len(terms)-1] != "word79" ||
		!slices.Equal(issues, []string{"#232"}) {
		t.Fatalf("terms = %v, issues = %v", terms, issues)
	}
}

func TestRecallTermsExtractIssueReferencesFromCompletePrompt(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		want   []string
	}{
		{name: "colon", prompt: "review issue:#232", want: []string{"#232"}},
		{name: "parentheses", prompt: "review (#232)", want: []string{"#232"}},
		{name: "slash and duplicate", prompt: "compare #232/#293 with #232", want: []string{"#232", "#293"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := recallTerms(tt.prompt)
			if !slices.Equal(got, tt.want) {
				t.Errorf("issues = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHookRecallTaskEvidence(t *testing.T) {
	t.Setenv("DROIDS_MEM_HOME", t.TempDir())
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetMaxOpenConns(1)
	if err := db.Init(conn); err != nil {
		t.Fatal(err)
	}
	s := store.New(conn)
	add := func(project, title, what, learned string) string {
		t.Helper()
		response, err := s.Save(t.Context(), store.SaveRequest{
			TaskType: project, Kind: "task_pattern", Title: title, What: what, Learned: learned,
		})
		if err != nil {
			t.Fatal(err)
		}
		return response.ID
	}
	target := add("project", "Release workflow provenance", "SLSA verification for releases", "Publish an attestation for each release")
	for i := range 9 {
		add("project", fmt.Sprintf("Release workflow maintenance %d", i), "Weekly maintenance", "Rotate the job schedule")
	}
	add("another-project", "Release workflow provenance", "Other SLSA work", "Check provenance before rebuilding")
	check := func(session, prompt string, want ...string) {
		t.Helper()
		var got []string
		for _, hit := range hookRecall(t.Context(), s, session, "project", prompt) {
			got = append(got, hit.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("recall for %q = %v, want %v", prompt, got, want)
		}
	}
	check("generic", "Could you update the release workflow?")
	check("provenance", "¿Podés ver la provenance del release workflow?", target)
	check("provenance", "SLSA provenance")
	ref := add("project", "Known decision #232", "Recorded as agreed", "Use scoped queries")
	add("project", "Version 232", "Unrelated version", "Keep the archive")
	add("project", "Known decision #2320", "Different decision", "Use global checks")
	check("reference", "¿Qué decidimos sobre #232?", ref)
	check("reference-colon", "issue:#232", ref)

	buried := add("project", "Decision from release planning", "Recorded for issue #991", "Build release artifacts in CI")
	for i := range 14 {
		// Use separate rows even though real Save would collapse these near duplicates.
		title := fmt.Sprintf("Version 991 migration %d", i)
		_, err := conn.Exec(`INSERT INTO memories(id, session_id, task_type, kind, title, what, learned, fingerprint, created_at, updated_at)
			VALUES (?, 'session', 'project', 'task_pattern', ?, 'Version 991 migration', 'Use a migration checklist', ?, 1, 1)`, title, title, title)
		if err != nil {
			t.Fatal(err)
		}
	}
	check("exact-lookup", "#991", buried)
}
