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

// Claude Code drops the whole skill when a command in it fails, so inject must
// exit 0 whatever happens. It also runs from any directory.
func TestE2E_SkillRulesInject(t *testing.T) {
	work := t.TempDir()
	db := filepath.Join(work, "mem.db")
	t.Setenv("DROIDS_MEM_DB", db)
	t.Setenv("DROIDS_MEM_HOME", work)
	t.Setenv("DROIDS_MEM_PROJECT", "")
	repo := gitInit(t, filepath.Join(work, "rules"))
	skill := filepath.Join(repo, ".claude", "skills", "check")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Inspect.")
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binaryPath, args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	inject := func(dir string) (string, string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binaryPath, "skill-rules", "inject", dir)
		cmd.Dir = work
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("inject %s: %v, stdout %q, stderr %q", dir, err, out, &stderr)
		}
		return string(out), stderr.String()
	}

	if out, diagnostic := inject(skill); out != "" || diagnostic != "" {
		t.Errorf("a project without rules costs tokens: stdout %q, stderr %q", out, diagnostic)
	}
	if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("inject created a database")
	}
	save := func(title, learned string) string {
		t.Helper()
		var saved struct{ ID string }
		mustParseJSON(t, []byte(run(repo, "save", "--task-type", "rules", "--kind", "user_rule",
			"--title", title, "--what", "Policy", "--learned", learned)), &saved)
		return saved.ID
	}
	longID := save("Long limit", "In March a fixture leaked. "+strings.Repeat("Then more happened. ", 20))
	if out, _ := inject(skill); out != "" {
		t.Errorf("unassigned skill: %q", out)
	}
	var review struct{ Ticket string }
	mustParseJSON(t, []byte(run(skill, "skill-rules", "review", "SKILL.md", longID)), &review)
	judge := exec.CommandContext(t.Context(), binaryPath, "skill-rules", "judge", "SKILL.md", longID, review.Ticket, "applicable")
	judge.Dir = skill
	if out, err := judge.CombinedOutput(); judge.ProcessState.ExitCode() != 2 || !bytes.Contains(out, []byte("--text")) {
		t.Fatalf("long rule: %v %s", err, out)
	}
	run(skill, "skill-rules", "judge", "SKILL.md", longID, review.Ticket, "applicable", "--text", "Keep count < 5.")
	shortID := save("Limit", "Ask first.")
	mustParseJSON(t, []byte(run(skill, "skill-rules", "review", "SKILL.md", shortID)), &review)
	run(skill, "skill-rules", "judge", "SKILL.md", shortID, review.Ticket, "applicable")
	want := "Approved rules:\n- Keep count < 5.\n- Ask first.\n"
	if out, diagnostic := inject(skill); out != want || diagnostic != "" {
		t.Errorf("rules = %q, want %q, stderr %q", out, want, diagnostic)
	}
	write("Different job.")
	if out, diagnostic := inject(skill); out != "" || !strings.Contains(diagnostic, "rules needing review: 2") {
		t.Errorf("withdrawn approvals: stdout %q, stderr %q", out, diagnostic)
	}
	other := gitInit(t, filepath.Join(work, "clone", "rules"))
	if err := os.WriteFile(filepath.Join(other, "SKILL.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"missing directory": filepath.Join(work, "nope"), "no skill file": repo, "another repository": other,
	} {
		if out, diagnostic := inject(dir); out != "" || !strings.HasPrefix(diagnostic, "droids-mem: skill rules unavailable: ") {
			t.Errorf("%s: stdout %q, stderr %q", name, out, diagnostic)
		}
	}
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
