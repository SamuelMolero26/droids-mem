package main_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestE2E_SkillRules(t *testing.T) {
	work := t.TempDir()
	dir := gitInit(t, filepath.Join(work, "rules"))
	db := filepath.Join(work, "mem.db")
	t.Setenv("DROIDS_MEM_DB", db)
	t.Setenv("DROIDS_MEM_HOME", work)
	t.Setenv("DROIDS_MEM_PROJECT", "")
	const path = ".opencode/skills/check/SKILL.md"
	writeSkill := func(text string) {
		t.Helper()
		name := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stderr bytes.Buffer
	run := func(code int, args ...string) []byte {
		t.Helper()
		stderr.Reset()
		cmd := exec.CommandContext(t.Context(), binaryPath, args...)
		cmd.Dir = dir
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
			t.Fatalf("%v: %v stdout=%s stderr=%s", args, err, out, stderr.String())
		}
		if code != 0 && (len(out) != 0 || !json.Valid(stderr.Bytes())) {
			t.Fatalf("error envelope: %s %s", out, stderr.String())
		}
		return out
	}
	writeSkill("Inspect fixtures.")
	run(1, "skill-rules", "refresh", path)
	if !strings.Contains(stderr.String(), "project_unbound") {
		t.Fatalf("refresh without a database: %s", stderr.String())
	}
	if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refresh created a database")
	}
	var saved struct{ ID string }
	mustParseJSON(t, run(0, "save", "--task-type", "rules", "--kind", "user_rule",
		"--title", "Fixture check", "--what", "Fixture policy", "--learned", "Use isolated fixtures."), &saved)
	// must not auto-claim an unbound project
	if run(1, "skill-rules", "refresh", path); !strings.Contains(stderr.String(), "project_unbound") {
		t.Fatalf("unbound refresh: %s", stderr.String())
	}
	var review struct{ Ticket string }
	mustParseJSON(t, run(0, "skill-rules", "review", path, saved.ID), &review)
	run(0, "skill-rules", "judge", path, saved.ID, review.Ticket, "applicable")
	run(5, "skill-rules", "judge", path, saved.ID, review.Ticket, "unsure")
	assertVisible := func(want bool) {
		t.Helper()
		out := run(0, "skill-rules", "refresh", path)
		if !json.Valid(out) || bytes.Contains(out, []byte("Use isolated fixtures.")) != want {
			t.Fatalf("visible=%t: %s", want, out)
		}
	}
	assertVisible(true)
	// A host may reach the same checkout through a symlink.
	link := filepath.Join(work, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	original := dir
	dir = link
	assertVisible(true)
	dir = original
	run(2, "skill-rules", "refresh", "../rules/"+path)
	run(2, "skill-rules", "judge", path, saved.ID, review.Ticket, "maybe")
	// Agents see 8-character ids, so the error has to point at the full ones.
	run(3, "skill-rules", "review", path, strings.ToLower(saved.ID[len(saved.ID)-8:]))
	if !strings.Contains(stderr.String(), "list --kind user_rule") {
		t.Fatalf("short id: %s", stderr.String())
	}
	if run(3, "skill-rules", "refresh", ".opencode/skills/typo/SKILL.md"); !strings.Contains(stderr.String(), "not_found") {
		t.Fatalf("missing skill file: %s", stderr.String())
	}
	writeSkill("Different job.")
	assertVisible(false)
	var bundle struct {
		NeedsReview []string `json:"needs_review"`
	}
	mustParseJSON(t, run(0, "skill-rules", "refresh", path), &bundle)
	if !slices.Equal(bundle.NeedsReview, []string{saved.ID}) {
		t.Fatalf("withdrawn approval not reported: %v", bundle.NeedsReview)
	}
	// Git rewrites the file with a new modification time on a branch switch.
	writeSkill("Inspect fixtures.")
	assertVisible(true)
	// Another worktree holding the same file keeps the approval.
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init"},
		{"worktree", "add", "-q", filepath.Join(work, "tree")},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	dir = filepath.Join(work, "tree")
	writeSkill("Inspect fixtures.")
	assertVisible(true)
	// Packages of one checkout can each have a skill at the same relative path.
	for _, pkg := range []string{"a", "b"} {
		dir = filepath.Join(original, "packages", pkg)
		writeSkill("Package " + pkg)
		mustParseJSON(t, run(0, "skill-rules", "review", path, saved.ID), &review)
		run(0, "skill-rules", "judge", path, saved.ID, review.Ticket, "applicable")
	}
	dir = filepath.Join(original, "packages", "a")
	assertVisible(true)
	dir = original
	if out := run(0, "skill-rules", "refresh", "packages/a/"+path); !bytes.Contains(out, []byte("Use isolated fixtures.")) {
		t.Fatalf("same skill from the checkout root: %s", out)
	}
	dir = gitInit(t, filepath.Join(work, "clone", "rules"))
	writeSkill("Inspect fixtures.")
	for _, args := range [][]string{{"refresh", path}, {"review", path, saved.ID}} {
		if run(5, append([]string{"skill-rules"}, args...)...); !strings.Contains(stderr.String(), "project_bound_elsewhere") {
			t.Fatalf("%v in another repository: %s", args, stderr.String())
		}
	}
	dir = original
	mustParseJSON(t, run(0, "skill-rules", "review", path, saved.ID), &review)
	writeSkill("Yet another job.")
	run(5, "skill-rules", "judge", path, saved.ID, review.Ticket, "applicable")
	assertVisible(false)
}

// Runs the adapter's own suite so `go test ./...` covers it.
func TestOpenCodeAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.CommandContext(t.Context(), node, "../../integrations/opencode/adapter.test.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
