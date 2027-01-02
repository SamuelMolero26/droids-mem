package main_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/state"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestE2E_HookGraphContext(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	events := []string{"SessionStart", "SubagentStart"}
	var sharedContext string

	for _, event := range events {
		t.Run(event, func(t *testing.T) {
			out := sessStdin(t, home, db,
				`{"hook_event_name":"`+event+`","session_id":"graph-context"}`,
				"session", "hook")
			var response struct {
				HookSpecificOutput struct {
					HookEventName     string `json:"hookEventName"`
					AdditionalContext string `json:"additionalContext"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out, &response); err != nil {
				t.Fatalf("parse hook output: %v\nraw: %s", err, out)
			}
			got := response.HookSpecificOutput
			if got.HookEventName != event {
				t.Errorf("hookEventName = %q, want %q", got.HookEventName, event)
			}
			if got.AdditionalContext == "" {
				t.Fatal("additionalContext is empty")
			}
			if sharedContext == "" {
				sharedContext = got.AdditionalContext
			} else if got.AdditionalContext != sharedContext {
				t.Errorf("additionalContext differs between lifecycle events")
			}
			for _, want := range []string{"graph_package", "graph_symbol", "ToolSearch", "graph_build_wait"} {
				if !strings.Contains(got.AdditionalContext, want) {
					t.Errorf("additionalContext missing %q", want)
				}
			}
		})
	}
}

// bumpChanges sends n meaningful PostToolUse events for the session.
func bumpChanges(t *testing.T, home, db, ccID string, n int) {
	t.Helper()
	for range n {
		sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"`+ccID+`","tool_name":"Edit"}`, "session", "hook")
	}
}

// sessStdin runs the binary with isolated DB+HOME and a stdin payload (the
// Claude Code hook JSON).
func sessStdin(t *testing.T, home, db, stdin string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(binaryPath, args...)
	cmd.Env = append(os.Environ(), "DROIDS_MEM_DB="+db, "DROIDS_MEM_HOME="+home)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Fatalf("hook %v exited %d (stderr: %s)", args, ee.ExitCode(), ee.Stderr)
		}
		t.Fatalf("hook %v: %v", args, err)
	}
	return out
}

// PostToolUse: a meaningful tool bumps the change counter; non-meaningful tools
// (Read, Bash) do not.
func TestE2E_HookPostToolUseCountsMeaningfulOnly(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")

	bumpChanges(t, home, db, "cc-h", state.IntakeThreshold)
	sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"cc-h","tool_name":"Read"}`, "session", "hook")
	sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"cc-h","tool_name":"Bash"}`, "session", "hook")

	b, err := os.ReadFile(filepath.Join(home, "sessions", "cc-h.count"))
	if err != nil {
		t.Fatalf("read count file: %v", err)
	}
	if got := strings.TrimSpace(string(b)); got != fmt.Sprint(state.IntakeThreshold) {
		t.Fatalf("expected count %d (Read and Bash ignored), got %s", state.IntakeThreshold, got)
	}
}

// Stop: with work accumulated and nothing staged, the hook emits a block
// decision re-prompting the model to stage.
func TestE2E_HookStopBlocksWhenUnstaged(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")

	bumpChanges(t, home, db, "cc-s", state.IntakeThreshold)
	out := sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"cc-s"}`, "session", "hook")
	var dec struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	mustParseJSON(t, out, &dec)
	if dec.Decision != "block" || dec.Reason == "" {
		t.Fatalf("expected block decision, got %+v", dec)
	}
}

// Stop with stop_hook_active set: never block, even when a block would
// otherwise fire — re-blocking a turn that is already continuing because of a
// Stop hook loops until the host force-ends it.
func TestE2E_HookStopStandsDownWhenStopHookActive(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")

	bumpChanges(t, home, db, "cc-a", state.IntakeThreshold)
	out := sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"cc-a","stop_hook_active":true}`, "session", "hook")
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("Stop with stop_hook_active should be silent, got %q", out)
	}
}

// Staging must satisfy the Stop gate. Only a further IntakeThreshold of
// changes on top of the stage re-arms the block.
func TestE2E_HookStopFreshStageNotStale(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")

	bumpChanges(t, home, db, "cc-f", state.IntakeThreshold)
	stageRun(t, home, db, "cc-f", "checkpointed run")

	out := sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"cc-f"}`, "session", "hook")
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("Stop right after staging should be silent, got %q", out)
	}

	// A threshold of new meaningful work makes the stage stale again.
	bumpChanges(t, home, db, "cc-f", state.IntakeThreshold)
	out = sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"cc-f"}`, "session", "hook")
	if !strings.Contains(string(out), "block") {
		t.Errorf("Stop after threshold of new changes should block, got %q", out)
	}
}

// Stop with no work accumulated: no output, no block.
func TestE2E_HookStopSilentWhenQuiet(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	out := sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"cc-q"}`, "session", "hook")
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("quiet Stop should be silent, got %q", out)
	}
}

// UserPromptSubmit offers a same-project memory once per session.
func TestE2E_HookUserPromptSubmitInjects(t *testing.T) {
	t.Setenv("DROIDS_MEM_PROJECT", "")
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	work := t.TempDir()
	repo := filepath.Join(work, "release-project")
	checkout := filepath.Join(work, "linked-checkout")
	git := func(args ...string) {
		t.Helper()
		gitArgs := append([]string{"-c", "core.hooksPath=" + filepath.Join(work, "unused-hooks")}, args...)
		if out, err := exec.Command("git", gitArgs...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", repo)
	git("-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.com",
		"-c", "commit.gpgsign=false", "commit", "-qm", "fixture", "--allow-empty")
	git("-C", repo, "worktree", "add", "-q", "--detach", checkout)
	nested := filepath.Join(checkout, "workflows")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}

	const title = "SLSA provenance for release.yml"
	const learned = "Request an attestation from the builder before publishing."
	const prompt = "SLSA provenance for release.yml"
	submit := func(cwd, session string) string {
		t.Helper()
		payload := fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":%q,"cwd":%q,"prompt":%q}`, session, cwd, prompt)
		return string(sessStdin(t, home, db, payload, "session", "hook"))
	}
	// Establish ownership at the main checkout before writing the first lesson.
	submit(repo, "cc-main")
	var relevant struct{ ID string }
	mustParseJSON(t, sess(t, home, db, "save",
		"--task-type", "release-project", "--kind", "error_resolution",
		"--title", title, "--what", "The release workflow lacked provenance.", "--learned", learned), &relevant)
	const otherTitle = "SLSA provenance settings in release.yml"
	var unrelated struct{ ID string }
	mustParseJSON(t, sess(t, home, db, "save",
		"--task-type", "another-project", "--kind", "error_resolution",
		"--title", otherTitle,
		"--what", "A separate project enabled attestations.", "--learned", "Pin the attestation action."), &unrelated)

	unrelatedRepo := filepath.Join(work, "other", "release-project")
	git("init", "-q", unrelatedRepo)
	if got := submit(unrelatedRepo, "cc-other"); got != "" {
		t.Fatalf("same basename leaked project memories: %q", got)
	}
	out := submit(nested, "cc-linked")
	for _, want := range []string{store.ShortID(relevant.ID), title, "[error_resolution]", "mem_get"} {
		if !strings.Contains(out, want) {
			t.Errorf("hook output missing %q: %s", want, out)
		}
	}
	for _, unwanted := range []string{learned, relevant.ID, store.ShortID(unrelated.ID), otherTitle} {
		if strings.Contains(out, unwanted) {
			t.Errorf("hook output includes %q: %s", unwanted, out)
		}
	}
	if got := submit(nested, "cc-linked"); got != "" {
		t.Errorf("repeat injection: %q", got)
	}
	if got := submit(work, "cc-unscoped"); got != "" {
		t.Errorf("injection without repo scope: %q", got)
	}
}

// File provenance (ADR-0021 Phase 2): PostToolUse captures touched file paths;
// SessionEnd flush records them under the summary's session_id; Bash (no path)
// is ignored.
func TestE2E_HookCapturesFileProvenanceOnFlush(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")

	// Stage with a known droids-mem session_id so we can query provenance after.
	sess(t, home, db, "session", "stage",
		"--session", "cc-p", "--session-id", "sess_prov",
		"--title", "provenance run", "--what", "touched files", "--learned", "remember paths")

	// Read + Edit carry file_path → captured. Bash carries none → ignored, but
	// still bumps the change counter to clear the intake gate.
	sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"cc-p","tool_name":"Read","tool_input":{"file_path":"/repo/a.go"}}`, "session", "hook")
	sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"cc-p","tool_name":"Edit","tool_input":{"file_path":"/repo/b.go"}}`, "session", "hook")
	for range 3 {
		sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"cc-p","tool_name":"Bash"}`, "session", "hook")
	}

	sessStdin(t, home, db, `{"hook_event_name":"SessionEnd","session_id":"cc-p"}`, "session", "hook")

	var fr struct {
		Files []string `json:"files"`
		Total int      `json:"total"`
	}
	mustParseJSON(t, sess(t, home, db, "session", "files", "--session-id", "sess_prov"), &fr)
	if fr.Total != 2 {
		t.Fatalf("provenance files = %+v, want 2 (a.go, b.go; Bash ignored)", fr)
	}
}

// SessionEnd: flushes the staged summary through the gate.
func TestE2E_HookSessionEndFlushes(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	stageRun(t, home, db, "cc-e", "the hooked run")
	bumpChanges(t, home, db, "cc-e", state.IntakeThreshold)
	sessStdin(t, home, db, `{"hook_event_name":"SessionEnd","session_id":"cc-e"}`, "session", "hook")

	var rs recentResp
	mustParseJSON(t, sess(t, home, db, "recent-sessions"), &rs)
	if rs.Total != 1 || rs.Sessions[0].Title != "the hooked run" {
		t.Fatalf("SessionEnd hook should have flushed the summary, got %+v", rs)
	}
}

func TestE2E_HookSessionEndRetainsStageOnSaveFailure(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	t.Setenv("DROIDS_MEM_HOME", home)
	if err := state.StageSummary("cc-hook-cap", state.StagedSummary{
		TaskType: "claude_session",
		Kind:     "session_summary",
		Title:    strings.Repeat("t", 100),
		What:     strings.Repeat("w", 2000),
		Learned:  strings.Repeat("l", 4096),
	}); err != nil {
		t.Fatalf("write legacy stage: %v", err)
	}
	bumpChanges(t, home, db, "cc-hook-cap", state.IntakeThreshold)

	sessStdin(t, home, db, `{"hook_event_name":"SessionEnd","session_id":"cc-hook-cap"}`, "session", "hook")
	if _, err := os.Stat(filepath.Join(home, "sessions", "cc-hook-cap.staged")); err != nil {
		t.Fatalf("SessionEnd removed stage after failed save: %v", err)
	}
}

// Codex reports an edit as apply_patch, and its sandbox blocks the stage
// command, so there the recap goes through mem_save. It is asked for once per
// IntakeThreshold edits: nothing tells the hook whether the agent saved one.
func TestE2E_HookCodexRecapRequest(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	edits := func(n int) {
		for range n {
			sessStdin(t, home, db, `{"hook_event_name":"PostToolUse","session_id":"thr","turn_id":"t","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch"}}`, "session", "hook")
		}
	}
	stop := func() string {
		return strings.TrimSpace(string(sessStdin(t, home, db, `{"hook_event_name":"Stop","session_id":"thr","turn_id":"t","stop_hook_active":false}`, "session", "hook")))
	}
	edits(state.IntakeThreshold - 1)
	if got := stop(); got != "" {
		t.Errorf("asked before %d edits: %s", state.IntakeThreshold, got)
	}
	edits(1)
	var dec struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	mustParseJSON(t, []byte(stop()), &dec)
	if dec.Decision != "block" || !strings.Contains(dec.Reason, "mem_save") || strings.Contains(dec.Reason, "session stage") {
		t.Errorf("recap request = %+v, want one that uses mem_save", dec)
	}
	if got := stop(); got != "" {
		t.Errorf("asked again on the next turn: %s", got)
	}
	edits(state.IntakeThreshold)
	if stop() == "" {
		t.Error("not asked again after as many new edits")
	}
}
