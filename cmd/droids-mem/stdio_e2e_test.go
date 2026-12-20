package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2E_ServeStdio drives `serve --stdio` over its stdin/stdout pipe:
// initialize must return the instructions with the end-of-run summary rule,
// tools/list the full 6-tool surface, and closing stdin must end
// the process cleanly (host-managed lifecycle).
func TestE2E_ServeStdio(t *testing.T) {
	workDir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, "serve", "--stdio")
	repoDir := filepath.Join(workDir, "billing")
	if out, err := exec.CommandContext(ctx, "git", "init", "-q", repoDir).CombinedOutput(); err != nil {
		t.Fatalf("init repo: %v: %s", err, out)
	}
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(),
		"DROIDS_MEM_PROJECT=",
		"DROIDS_MEM_DB="+filepath.Join(workDir, "mem.db"),
		"DROIDS_MEM_HOME="+workDir,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	reader := bufio.NewReader(stdout)
	send := func(msg string) {
		t.Helper()
		if _, err := fmt.Fprintln(stdin, msg); err != nil {
			t.Fatalf("write stdin: %v (stderr: %s)", err, stderr.String())
		}
	}
	recv := func() map[string]any {
		t.Helper()
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stdout: %v (stderr: %s)", err, stderr.String())
		}
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		return resp
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`)
	init := recv()
	result, _ := init["result"].(map[string]any)
	if result == nil {
		t.Fatalf("initialize returned no result: %v", init)
	}
	instr, _ := result["instructions"].(string)
	if !strings.Contains(instr, "session_summary") {
		t.Errorf("stdio instructions missing the end-of-run summary rule; got %q", instr)
	}

	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := recv()
	toolsResult, _ := tools["result"].(map[string]any)
	list, _ := toolsResult["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range list {
		if m, ok := tl.(map[string]any); ok {
			if n, _ := m["name"].(string); n != "" {
				names[n] = true
			}
		}
	}
	for _, want := range []string{"mem_save", "mem_search", "mem_context", "mem_get", "graph_symbol", "graph_package"} {
		if !names[want] {
			t.Errorf("tools/list missing %s (got %v)", want, names)
		}
	}

	for i, project := range []string{"billing", "inventory"} {
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"mem_context","arguments":{"task_type":%q}}}`, 100+i, project))
		msg := recv()
		res, ok := msg["result"].(map[string]any)
		if !ok || (res["isError"] == true) != (project != "billing") {
			t.Fatalf("stdio project %s: %v", project, msg)
		}
	}

	if !testing.Short() {
		repo := graphPackageAliasRepo(t)
		id := 2
		checkGraphPackageAliasCalls(t, repo, func(args string) (bool, string) {
			id++
			send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"graph_package","arguments":%s}}`, id, args))
			return toolResultText(t, "graph_package", recv())
		})
	}

	// Host-managed lifecycle: stdin EOF ends the process.
	_ = stdin.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
		// exit after EOF is the contract; exit code varies by transport impl.
	case <-time.After(5 * time.Second):
		t.Fatalf("process did not exit on stdin EOF; stderr: %s", stderr.String())
	}
}
