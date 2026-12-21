package main_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Memories that predate workspace binding must work after an upgrade with no
// manual step. Only a same-name repository needs the operator, through `bind`.
func TestE2E_ExistingProjectOpensByDefault(t *testing.T) {
	work := t.TempDir()
	db := filepath.Join(work, "mem.db")
	env := append(os.Environ(), "DROIDS_MEM_PROJECT=", "DROIDS_MEM_DB="+db, "DROIDS_MEM_HOME="+work)
	repo := gitInit(t, filepath.Join(work, "a", "billing"))
	clone := gitInit(t, filepath.Join(work, "b", "billing"))
	cli(t, db, nil, "save", "--task-type", "billing", "--kind", "user_rule",
		"--title", "Rounding", "--what", "corrected", "--learned", "Round totals half-even")

	bind := func(dir string, wantExit int, args ...string) (stdout, stderr string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binaryPath, append([]string{"bind"}, args...)...)
		cmd.Dir, cmd.Env = dir, env
		var errOut strings.Builder
		cmd.Stderr = &errOut
		out, err := cmd.Output()
		code := 0
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatalf("bind: %v", err)
		}
		if code != wantExit {
			t.Fatalf("bind in %s exited %d, want %d\nstdout: %s\nstderr: %s", dir, code, wantExit, out, errOut.String())
		}
		return string(out), errOut.String()
	}

	if isErr, text := stdioContext(t, repo, env, "billing"); isErr || !strings.Contains(text, "half-even") {
		t.Fatalf("first open = %s, want the existing rule", text)
	}
	if isErr, text := stdioContext(t, clone, env, "billing"); !isErr || !strings.Contains(text, "droids-mem bind") {
		t.Fatalf("same-name repository = %s, want an error naming `droids-mem bind`", text)
	}

	out, _ := bind(repo, 0) // already bound: reports, changes nothing
	var bound struct {
		Status, Project string
		Memories        int
	}
	mustParseJSON(t, []byte(out), &bound)
	if bound.Status != "bound" || bound.Project != "billing" || bound.Memories != 1 {
		t.Fatalf("bind = %s, want billing bound with its 1 existing memory", out)
	}

	// Another repository with the same name must not take the project silently.
	if _, stderr := bind(clone, 5); !strings.Contains(stderr, "--force") {
		t.Errorf("conflict = %s, want it to name --force", stderr)
	}
	if isErr, text := stdioContext(t, clone, env, "billing"); !isErr {
		t.Fatalf("refused bind still opened the project: %s", text)
	}

	// --force is the way back after a checkout moves; it transfers, not shares.
	bind(clone, 0, "--force")
	if isErr, text := stdioContext(t, clone, env, "billing"); isErr {
		t.Fatalf("context after forced bind: %s", text)
	}
	if isErr, text := stdioContext(t, repo, env, "billing"); !isErr {
		t.Fatalf("previous checkout kept access after transfer: %s", text)
	}

	// A folder name that is not a slug works too, passed exactly as on disk.
	odd := gitInit(t, filepath.Join(work, "My App"))
	if isErr, text := stdioContext(t, odd, env, "My App"); isErr {
		t.Fatalf("context in a folder with a space: %s", text)
	}
	if isErr, text := stdioContext(t, work, append(env, "DROIDS_MEM_PROJECT=My App"), "My App"); isErr {
		t.Fatalf("context with a non-slug override: %s", text)
	}

	bind(work, 2) // not a Git repository
}

func gitInit(t *testing.T, dir string) string {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

// stdioContext calls mem_context through a fresh `serve --stdio` in dir.
func stdioContext(t *testing.T, dir string, env []string, project string) (bool, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binaryPath, "serve", "--stdio")
	cmd.Dir, cmd.Env = dir, env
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
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	r := bufio.NewReader(stdout)
	call := func(msg string) map[string]any {
		t.Helper()
		if _, err := fmt.Fprintln(stdin, msg); err != nil {
			t.Fatal(err)
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var resp map[string]any
		mustParseJSON(t, line, &resp)
		return resp
	}
	call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`)
	if _, err := fmt.Fprintln(stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); err != nil {
		t.Fatal(err)
	}
	return toolResultText(t, "mem_context", call(fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mem_context","arguments":{"task_type":%q}}}`, project)))
}
