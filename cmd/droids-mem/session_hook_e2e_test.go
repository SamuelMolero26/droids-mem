package main_test

import (
	"database/sql"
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

func TestE2E_HookCodexCheckpoint(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "mem.db")
	repo := filepath.Join(t.TempDir(), "checkpoint-project")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("init repo: %v: %s", err, out)
	}
	t.Setenv("DROIDS_MEM_PROJECT", "")
	const sessionID = "codex-thread-fixture"
	edits := func(n int, turn string) {
		for range n {
			event := fmt.Sprintf(`{"hook_event_name":"PostToolUse","session_id":%q,"turn_id":%q,"tool_name":"apply_patch"}`, sessionID, turn)
			sessStdin(t, home, db, event, "session", "hook")
		}
	}
	stop := func(turn string, active bool, cwd string) string {
		event := fmt.Sprintf(`{"hook_event_name":"Stop","session_id":%q,"turn_id":%q,"cwd":%q,"stop_hook_active":%t}`, sessionID, turn, cwd, active)
		return strings.TrimSpace(string(sessStdin(t, home, db, event, "session", "hook")))
	}
	requireCheckpoint := func(turn string) {
		t.Helper()
		var decision struct {
			Decision string
			Reason   string
		}
		mustParseJSON(t, []byte(stop(turn, false, repo)), &decision)
		if decision.Decision != "block" || !strings.Contains(decision.Reason, "mem_checkpoint") ||
			!strings.Contains(decision.Reason, sessionID) || !strings.Contains(decision.Reason, turn) {
			t.Fatalf("checkpoint prompt = %+v", decision)
		}
	}
	edits(state.IntakeThreshold-1, "turn-1")
	if out := stop("turn-1", false, repo); out != "" {
		t.Fatalf("checkpoint below threshold: %s", out)
	}
	edits(1, "turn-1")
	if out := stop("turn-1", false, t.TempDir()); out != "" {
		t.Fatalf("checkpoint for unbound workspace: %s", out)
	}
	requireCheckpoint("turn-1")
	if out := stop("turn-1", true, repo); out != "" {
		t.Fatalf("checkpoint blocked its continuation: %s", out)
	}
	otherRepo := filepath.Join(t.TempDir(), "other-project")
	if out, err := exec.Command("git", "init", "-q", otherRepo).CombinedOutput(); err != nil {
		t.Fatalf("init other repo: %v: %s", err, out)
	}
	checkpointMCP(t, home, db, otherRepo)("mem_checkpoint", map[string]any{
		"session_id": sessionID, "turn_id": "turn-1", "decline": true,
	}, true)
	call := checkpointMCP(t, home, db, repo)
	for i := range 5 {
		call("mem_save", map[string]any{
			"task_type": "checkpoint-project", "kind": "session_summary",
			"title": fmt.Sprintf("Manual recap %d", i), "what": "Curated", "learned": "Keep this",
		}, false)
	}
	recap := func(turn, title, learned string, wantError bool) {
		t.Helper()
		call("mem_checkpoint", map[string]any{
			"session_id": sessionID, "turn_id": turn,
			"title": title, "what": "Changed files", "learned": learned,
		}, wantError)
	}
	recap("turn-1", "First checkpoint", "", true)
	if out := stop("turn-2", false, repo); out != "" {
		t.Fatalf("checkpoint repeated without new edits: %s", out)
	}
	edits(1, "turn-3")
	requireCheckpoint("turn-3")
	recap("turn-1", "Stale checkpoint", "Must be refused", true)
	edits(1, "turn-3")
	if out := stop("turn-3", false, repo); out != "" {
		t.Fatalf("checkpoint repeated in same turn: %s", out)
	}
	recap("turn-3", "First checkpoint", "Run focused checks", false)
	recap("turn-3", "Unrequested duplicate call", "Must be refused", true)

	edits(state.IntakeThreshold-1, "turn-4")
	requireCheckpoint("turn-4")
	recap("turn-4", "Second checkpoint", "Check host wire", false)
	edits(state.IntakeThreshold, "turn-5")
	requireCheckpoint("turn-5")
	recap("turn-5", "Second checkpoint", "Check host wire", false)
	edits(1, "turn-6")
	if out := stop("turn-6", false, repo); out != "" {
		t.Fatalf("duplicate recap failed to acknowledge intake: %s", out)
	}
	edits(state.IntakeThreshold-1, "turn-7")
	requireCheckpoint("turn-7")
	call("mem_checkpoint", map[string]any{"session_id": sessionID, "turn_id": "turn-7", "decline": true}, false)
	edits(1, "turn-8")
	if out := stop("turn-8", false, repo); out != "" {
		t.Fatalf("decline failed to acknowledge intake: %s", out)
	}

	conn, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var manual, automatic, sessions int
	err = conn.QueryRow(`SELECT COUNT(*) FILTER (WHERE origin='manual'),
		COUNT(*) FILTER (WHERE origin='auto'),
		COUNT(DISTINCT session_id) FILTER (WHERE origin='auto')
		FROM memories WHERE task_type='checkpoint-project' AND kind='session_summary'`).Scan(&manual, &automatic, &sessions)
	if err != nil || manual != 5 || automatic != 2 || sessions != 1 {
		t.Fatalf("stored checkpoints: manual=%d auto=%d auto sessions=%d, err=%v", manual, automatic, sessions, err)
	}
}

func checkpointMCP(t *testing.T, home, db, cwd string) func(string, map[string]any, bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binaryPath, "serve", "--stdio")
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "DROIDS_MEM_DB="+db, "DROIDS_MEM_HOME="+home)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	encoder, decoder := json.NewEncoder(stdin), json.NewDecoder(stdout)
	id := 0
	send := func(method string, params any) map[string]any {
		t.Helper()
		req := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if method != "notifications/initialized" {
			id++
			req["id"] = id
		}
		if err := encoder.Encode(req); err != nil {
			t.Fatal(err)
		}
		if req["id"] == nil {
			return nil
		}
		var response struct {
			Result map[string]any
			Error  any
		}
		if err := decoder.Decode(&response); err != nil || response.Error != nil {
			t.Fatalf("%s: RPC error %v, read error %v", method, response.Error, err)
		}
		return response.Result
	}
	send("initialize", map[string]any{
		"protocolVersion": "2024-11-05", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "checkpoint", "version": "1"},
	})
	send("notifications/initialized", nil)
	return func(name string, args map[string]any, wantError bool) {
		t.Helper()
		result := send("tools/call", map[string]any{"name": name, "arguments": args})
		if gotError := result["isError"] == true; gotError != wantError {
			t.Fatalf("%s returned %v, want error=%t", name, result, wantError)
		}
	}
}
