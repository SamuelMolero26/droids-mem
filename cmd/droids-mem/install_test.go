package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCodexUsesEffectiveHomeAndRefreshesManagedCommand(t *testing.T) {
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex settings")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codexHome)
	if err := os.Mkdir(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(codexHome, "config.toml")
	pre := "# Example: [mcp_servers.droids-mem]\nmodel = \"example\"\n"
	if err := os.WriteFile(path, []byte(pre), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installCodex("/removed/droids-mem"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(b), pre) || !strings.Contains(string(b), "/removed/droids-mem") ||
		!strings.Contains(string(b), `env_vars = ["DROIDS_MEM_PROJECT", "DROIDS_MEM_HOME", "DROIDS_MEM_DB"]`) {
		t.Fatalf("effective config = %q, %v", b, err)
	}
	b = []byte(strings.ReplaceAll(string(b), `["DROIDS_MEM_PROJECT", "DROIDS_MEM_HOME", "DROIDS_MEM_DB"]`,
		`["MY_RUNTIME", "DROIDS_MEM_HOME"]`))
	approval := "\n[mcp_servers.\"droids-mem\".tools.mem_save] # keep approval\napproval_mode = \"approve\"\n"
	if err := os.WriteFile(path, append(b, approval...), 0o600); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(home, "new binary's path")
	if err := os.WriteFile(self, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := installCodex(self); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "/removed/droids-mem") || !strings.HasSuffix(string(b), approval) ||
		!strings.Contains(string(b), `env_vars = ["DROIDS_MEM_PROJECT", "DROIDS_MEM_DB", "MY_RUNTIME", "DROIDS_MEM_HOME"]`) {
		t.Fatalf("refreshed config = %q, %v", b, err)
	}
	hooksPath := filepath.Join(codexHome, "hooks.json")
	b, err = os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	var hooks struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	if err := json.Unmarshal(b, &hooks); err != nil {
		t.Fatal(err)
	}
	command := hooks.Hooks["SessionStart"][0].Hooks[0].Command
	out, err := exec.Command("/bin/sh", "-c", command).CombinedOutput()
	if err != nil || string(out) != "session hook\n" {
		t.Fatalf("generated command %q: %q, %v", command, out, err)
	}
	if _, err := uninstallCodex(); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(path)
	if err != nil || string(b) != pre {
		t.Fatalf("uninstalled config = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("default home should be untouched, stat = %v", err)
	}
}

// Codex asks before every tool that writes, and codex exec cancels it. Install
// approves the whole server, but never over a choice the user already made.
func TestEditCodexConfigApprovesToolsOnce(t *testing.T) {
	const approve = `default_tools_approval_mode = "approve"`
	const prompt = `default_tools_approval_mode = "prompt"`
	const server = "command = \"/bin/droids-mem\"\nargs = [\"serve\", \"--stdio\"]\n"
	const inline = `command = "/bin/droids-mem", args = ["serve", "--stdio"]`
	for _, tc := range []struct{ name, in, want, not string }{
		{"new config", "", approve, ""},
		{"new inline server", "mcp_servers = { other = { command = \"o\" } }\n", approve, ""},
		{"existing server", codexMCPMarker + "\n" + server, approve, ""},
		{"existing dotted keys", "[mcp_servers]\ndroids-mem.command = \"/bin/droids-mem\"\ndroids-mem.args = [\"serve\", \"--stdio\"]\n", "droids-mem." + approve, ""},
		{"existing inline server", "mcp_servers = { droids-mem = { " + inline + " } }\n", approve, ""},
		{"user wants to be asked", codexMCPMarker + "\n" + server + prompt + "\n", prompt, approve},
		{"user wants to be asked, inline", "mcp_servers = { droids-mem = { " + inline + ", " + prompt + " } }\n", prompt, approve},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := editCodexConfig(tc.in, "/bin/droids-mem")
			if err != nil || strings.Count(got, tc.want) != 1 || (tc.not != "" && strings.Contains(got, tc.not)) {
				t.Fatalf("config = %q, %v, want one %q", got, err, tc.want)
			}
			if again, changed, err := editCodexConfig(got, "/bin/droids-mem"); err != nil || changed || again != got {
				t.Errorf("second install changed it: %q, %v", again, err)
			}
		})
	}
}

func TestEditCodexConfigPreservesInlineMCPServers(t *testing.T) {
	sibling := ` other = { command = "other", args = ["comma, brace} # marker"] }`
	start, end := "mcp_servers = {", " } # keep sibling comment\n"
	original := start + sibling + end
	next, changed, err := editCodexConfig(original, "/old/droids-mem")
	if err != nil || !changed || !strings.Contains(next, sibling) || !strings.HasSuffix(next, end) {
		t.Fatalf("install = %q, %t, %v", next, changed, err)
	}
	removed, changed, err := editCodexConfig(next, "")
	if err != nil || !changed || removed != original {
		t.Fatalf("uninstall = %q, %t, %v", removed, changed, err)
	}
	approval := `tools = { mem_save = { approval_mode = "approve" } }`
	const managed = "'droids-mem' = { command = \"/old/droids-mem\", " +
		"args = [\"serve\", # keep args comment\n\"--stdio\"], "
	existing := start + " " + managed + approval + " }," + sibling + end
	next, changed, err = editCodexConfig(existing, "/new/droids-mem")
	if err != nil || !changed || !strings.Contains(next, `command = "/new/droids-mem"`) ||
		!strings.Contains(next, approval) || !strings.Contains(next, sibling) ||
		!strings.Contains(next, `env_vars = ["DROIDS_MEM_PROJECT", "DROIDS_MEM_HOME", "DROIDS_MEM_DB"]`) {
		t.Fatalf("reinstall = %q, %t, %v", next, changed, err)
	}
	same, changed, err := editCodexConfig(next, "/new/droids-mem")
	if err != nil || changed || same != next {
		t.Fatalf("idempotent reinstall = %q, %t, %v", same, changed, err)
	}
	removed, changed, err = editCodexConfig(next, "")
	if err != nil || !changed || removed != original {
		t.Fatalf("uninstall prior inline server = %q, %t, %v", removed, changed, err)
	}
}

func TestEditCodexConfigPreservesInlineTrivia(t *testing.T) {
	const pre = "mcp_servers = {\n"
	const owned = "  droids-mem = { command = \"droids-mem\" },\n"
	const sibling = "  # keep comment for sibling\n  other = { command = \"other\" },\n"
	const end = "} # trailing comment\n"
	for _, tc := range []struct{ in, want string }{
		{in: pre + owned + sibling + end, want: pre + sibling + end},
		{in: pre + owned + end, want: pre + end},
	} {
		got, changed, err := editCodexConfig(tc.in, "")
		if err != nil || !changed || got != tc.want {
			t.Errorf("remove = %q, %t, %v, want %q", got, changed, err, tc.want)
		}
	}
	original := pre + "  other = { command = \"other\" } # sibling value comment\n" + end
	next, changed, err := editCodexConfig(original, "/new/droids-mem")
	if err != nil || !changed || !strings.Contains(next, `droids-mem = { command = "/new/droids-mem"`) ||
		strings.Index(next, "droids-mem =") > strings.Index(next, "# sibling value comment") {
		t.Fatalf("install beside sibling value comment = %q, %t, %v", next, changed, err)
	}
	removed, changed, err := editCodexConfig(next, "")
	if err != nil || !changed || removed != original {
		t.Fatalf("remove beside sibling value comment = %q, %t, %v", removed, changed, err)
	}
}

func TestMergeHooksPreservesSiblingCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	input := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"other-tool session hook","timeout":8},{"type":"command","command":"/old/droids-mem session hook"},{"type":"command","command":"/new/droids-mem session hook"},{"type":"command","command":"/new/droids-mem session hook"}]}]}}`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	current := "/new/droids-mem session hook"
	if _, err := mergeHooksInto(path, current); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.Count(string(b), current) != len(claudeHookEvents) ||
		strings.Contains(string(b), "/old/droids-mem") || !strings.Contains(string(b), "other-tool session hook") {
		t.Fatalf("merged hooks = %s, %v", b, err)
	}
	if _, err := removeHooksFrom(path); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(b), current) || !strings.Contains(string(b), "other-tool session hook") ||
		!strings.Contains(string(b), `"timeout": 8`) {
		t.Fatalf("remaining hooks = %s, %v", b, err)
	}
}

// People write this hook by hand in several ways. One that is not recognized
// stays next to the new one, so every event counts twice, and survives uninstall.
func TestMergeHooksRecognizesHandWrittenCommands(t *testing.T) {
	const current = "/new/droids-mem session hook"
	for _, written := range []string{
		"droids-mem session hook",
		`"droids-mem" session hook`,
		"~/go/bin/droids-mem session hook",
		`"$HOME/go/bin/droids-mem" session hook`,
		"DROIDS_MEM_DB=/x/mem.db /old/droids-mem session hook",
		"/old/droids-mem session hook 2>/dev/null || true",
		"'/my tools/custom-name' session hook # droids-mem",
	} {
		t.Run(written, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hooks.json")
			input, err := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{newHookEntry("", written)}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, input, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := mergeHooksInto(path, current); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil || strings.Count(string(b), "session hook") != len(claudeHookEvents) {
				t.Errorf("install left two hooks for one event: %s, %v", b, err)
			}
			if err := os.WriteFile(path, input, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := removeHooksFrom(path); err != nil {
				t.Fatal(err)
			}
			if b, err = os.ReadFile(path); err != nil || strings.Contains(string(b), "session hook") {
				t.Errorf("uninstall left the hook behind: %s, %v", b, err)
			}
		})
	}
}

func TestMergeHooksRejectsMalformedSettings(t *testing.T) {
	for _, input := range []string{`null`, `{"hooks":[]}`, `{"hooks":{"Stop":{"hooks":[]}}}`,
		`{"hooks":{"Stop":[{"hooks":[null]}]}}`} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hooks.json")
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := mergeHooksInto(path, "/new/droids-mem session hook"); err == nil {
				t.Error("expected invalid hooks error")
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != input {
				t.Fatalf("malformed config was altered: %s, %v", b, err)
			}
		})
	}
}

func TestInstallSummary(t *testing.T) {
	got := installSummary([]hostOutcome{
		{name: "Claude Code", found: true, err: errors.Join(errors.New("first problem"), errors.New("second problem"))},
		{name: "Codex", found: true, next: "run /hooks"},
		{name: "OpenCode"},
	})
	want := "droids-mem is set up in 1 of 2 agent tools found.\n\n" +
		"  ✗ Claude Code  first problem; second problem\n" +
		"  ✓ Codex        ready; run /hooks\n" +
		"  - OpenCode     not found\n\n" +
		"Restart open sessions to start using it."
	if got != want {
		t.Errorf("summary:\n%s\nwant:\n%s", got, want)
	}
	if got := installSummary([]hostOutcome{{name: "Codex"}}); !strings.HasPrefix(got, "No supported agent tool found.") {
		t.Errorf("summary with nothing found:\n%s", got)
	}
}

// appendClaudeSnippet must append once and leave an already-snippeted
// CLAUDE.md untouched (the install --all idempotency contract).
func TestAppendClaudeSnippet_Idempotent(t *testing.T) {
	t.Chdir(t.TempDir()) // --project mode targets ./CLAUDE.md

	path, appended, err := appendClaudeSnippet(true)
	if err != nil || !appended {
		t.Fatalf("first append: appended=%v err=%v", appended, err)
	}
	if _, appended, err = appendClaudeSnippet(true); err != nil || appended {
		t.Fatalf("second append must be a no-op: appended=%v err=%v", appended, err)
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(b), claudeSnippetMarker); got != 1 {
		t.Errorf("snippet marker appears %d times, want 1", got)
	}
}

// A stale session-hook registration (old binary path, e.g. a temp build that
// ran install) must be replaced by the canonical entry, never stacked beside
// it — two live registrations double-count the intake gate. Unrelated user
// hooks in the same event survive.
func TestMergeHooksInto_ReplacesStaleSessionHookEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	stale := map[string]any{
		"hooks": map[string]any{
			"Stop": []any{
				newHookEntry("", "/tmp/scratch/dm session hook"),
				newHookEntry("", "/tmp/scratch/dm session hook"), // duplicate
				map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "codegraph sync"}}},
			},
			"PostToolUse": []any{
				// drifted matcher from an older release
				newHookEntry("Edit|Write|Bash", "/usr/local/bin/droids-mem session hook"),
			},
		},
	}
	b, _ := json.Marshal(stale)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	hookCmd := "/usr/local/bin/droids-mem session hook"
	added, err := mergeHooksInto(path, hookCmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != len(claudeHookEvents) {
		t.Errorf("all events should be touched, got %v", added)
	}

	out, _ := os.ReadFile(path)
	settings := map[string]any{}
	if err := json.Unmarshal(out, &settings); err != nil {
		t.Fatal(err)
	}
	hooks := settings["hooks"].(map[string]any)

	stop := hooks["Stop"].([]any)
	if len(stop) != 2 { // user's codegraph hook + one canonical entry
		t.Fatalf("Stop should hold user hook + 1 canonical entry, got %d: %s", len(stop), out)
	}
	if got := strings.Count(string(out), hookCmd); got != len(claudeHookEvents) ||
		strings.Contains(string(out), "/tmp/scratch/dm") {
		t.Errorf("expected one canonical session hook per event: %s", out)
	}

	ptu := hooks["PostToolUse"].([]any)
	if len(ptu) != 1 {
		t.Fatalf("PostToolUse should hold exactly the canonical entry, got %d", len(ptu))
	}
	if m, _ := ptu[0].(map[string]any)["matcher"].(string); m != claudeHookEvents[0].matcher {
		t.Errorf("drifted matcher not canonicalized: %q", m)
	}

	// Re-run: idempotent, nothing touched.
	added, err = mergeHooksInto(path, hookCmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 0 {
		t.Errorf("re-run should touch nothing, got %v", added)
	}
}

// A CLAUDE.md with prior unrelated content keeps it and gains the snippet.
func TestAppendClaudeSnippet_PreservesExistingContent(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("CLAUDE.md", []byte("# my rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	path, appended, err := appendClaudeSnippet(true)
	if err != nil || !appended {
		t.Fatalf("append: appended=%v err=%v", appended, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "# my rules\n") || !strings.Contains(string(b), claudeSnippetMarker) {
		t.Errorf("existing content not preserved alongside snippet:\n%s", b)
	}
}
