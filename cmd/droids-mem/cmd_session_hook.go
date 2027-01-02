package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/samuelmolero26/droids-mem/internal/state"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"github.com/spf13/cobra"
)

// hookInput is the subset of the Claude Code hook stdin JSON this adapter reads.
// Field names follow the Claude Code hooks spec (verify against your version).
type hookInput struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	CWD           string `json:"cwd"`
	Prompt        string `json:"prompt"`
	ToolName      string `json:"tool_name"`
	// ToolInput is the tool's argument object; only the file-path fields matter
	// here (file-provenance capture, ADR-0021 Phase 2).
	ToolInput struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	} `json:"tool_input"`
	// StopHookActive is true when the turn is already continuing because a Stop
	// hook blocked it. Blocking again while it's set loops until the host's cap
	// force-ends the turn, so the Stop case must stand down.
	StopHookActive bool `json:"stop_hook_active"`
	// TurnID is only sent by Codex.
	TurnID string `json:"turn_id"`
}

type hookOutput struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

type hookSpecificOutput struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

// meaningfulTools are the PostToolUse tools that count toward the intake gate
// (ADR-0016 pt 5) — file edits only. Bash is deliberately excluded: trivial
// shell commands (ls, git status, go test) tripped the Stop gate on read-only
// sessions, forcing a summary turn where nothing changed.
var meaningfulTools = map[string]bool{
	"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true,
}

// fileTools are the PostToolUse tools whose tool_input names a file the session
// read or changed (ADR-0021 Phase 2 provenance). Includes Read — a file the
// session read is provenance too — but not Bash (its arg is a command, not a
// path).
var fileTools = map[string]bool{
	"Read": true, "Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true,
}

// hookFilePath extracts the touched file path from a hook's tool_input, or ""
// when the tool carries none.
func hookFilePath(in hookInput) string {
	if !fileTools[in.ToolName] {
		return ""
	}
	if in.ToolInput.FilePath != "" {
		return in.ToolInput.FilePath
	}
	return in.ToolInput.NotebookPath
}

// newSessionHookCmd is the native hook entry point for Claude Code and Codex: one command,
// driven by the hook JSON on stdin, dispatched on hook_event_name. Replaces the
// jq shell glue — no external dependency, fully testable. `settings.json` points
// every hook event at `droids-mem session hook`.
//
// Every path fails open (exit 0, best-effort): a memory hiccup must never break
// the user's Claude Code session.
func newSessionHookCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "hook [event]",
		Short: "Claude Code and Codex hook entry point (reads hook JSON on stdin; dispatches by event)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, _ := io.ReadAll(cmd.InOrStdin())
			var in hookInput
			_ = json.Unmarshal(raw, &in) // tolerate malformed input — fail open

			event := in.HookEventName
			if len(args) == 1 {
				event = args[0] // explicit override (testing / when stdin lacks it)
			}

			switch normalizeEvent(event) {
			case "posttooluse":
				if in.TurnID != "" && in.ToolName == "apply_patch" {
					_ = state.CountCodexChange(in.SessionID)
					return nil
				}
				if in.SessionID != "" && meaningfulTools[in.ToolName] {
					_, _ = state.IncrementChange(in.SessionID)
				}
				if in.SessionID != "" {
					if fp := hookFilePath(in); fp != "" {
						_ = state.AppendFiles(in.SessionID, []string{fp})
					}
				}
			case "stop":
				if in.SessionID == "" || in.StopHookActive {
					return nil
				}
				if in.TurnID != "" {
					requestCodexCheckpoint(cmd.Context(), a, in)
				} else if sessionNeedsStage(in.SessionID) {
					emitStopBlock(stageReason(in.SessionID))
				}
			case "sessionend":
				if in.SessionID != "" {
					if s, err := a.store(); err == nil {
						res := flushSession(cmd.Context(), s, in.SessionID)
						if res.err == nil {
							_ = state.ClearSession(in.SessionID)
						}
					}
				}
			case "sessionstart":
				// No server to start: the host spawns `serve --stdio` itself and
				// owns its lifecycle. This used to re-exec ensure-server, which
				// meant every `claude` CLI invocation resurrected a listener
				// nobody connects to.
				if s, err := a.store(); err == nil {
					recoverOrphans(cmd.Context(), s)
				}
				emitGraphContext(cmd.OutOrStdout(), "SessionStart")
			case "subagentstart":
				emitGraphContext(cmd.OutOrStdout(), "SubagentStart")
			case "userpromptsubmit":
				if in.SessionID == "" || strings.TrimSpace(in.Prompt) == "" || !filepath.IsAbs(in.CWD) {
					return nil
				}
				s, err := a.store()
				if err != nil {
					return nil //nolint:nilerr // Prompt recall must never block a host when storage is unavailable.
				}
				project := workspaceProject(cmd.Context(), s, in.CWD)
				if project != "" {
					rows := hookRecall(cmd.Context(), s.ForProject(project), in.SessionID, project, in.Prompt)
					writeHookRelevance(cmd.OutOrStdout(), rows)
				}
			}
			return nil
		},
	}
}

// Both stdio and prompt hooks use the host workspace, not a tool argument.
// Linked worktrees share the main checkout's common .git directory.
func workspaceProject(ctx context.Context, s *store.Store, cwd string) string {
	if project := os.Getenv("DROIDS_MEM_PROJECT"); project != "" {
		return store.ProjectSlug(project)
	}
	name, common, ok := gitWorkspace(ctx, cwd)
	if !ok {
		return ""
	}
	project, err := s.ResolveWorkspace(ctx, name, common)
	if err != nil {
		return ""
	}
	return project
}

// gitWorkspace names the main checkout containing cwd and its canonical Git
// common directory.
func gitWorkspace(ctx context.Context, cwd string) (name, common string, ok bool) {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return "", "", false
	}
	root, common, ok := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
	if !ok || !filepath.IsAbs(root) || !filepath.IsAbs(common) {
		return "", "", false
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return "", "", false
	}
	if filepath.Base(common) == ".git" {
		root = filepath.Dir(common)
	}
	return filepath.Base(root), common, true
}

func writeHookRelevance(w io.Writer, results []store.SearchResult) {
	if len(results) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("Possibly relevant project memories. Open with mem_get if helpful.\n")
	for _, r := range results {
		fmt.Fprintf(&b, "- %s [%s] %s%s\n", store.ShortID(r.ID), r.Kind, r.Title, conflictNote(r))
	}
	_, _ = io.WriteString(w, b.String())
}

func conflictNote(r store.SearchResult) string {
	if len(r.ConflictsWith) == 0 {
		return ""
	}
	return " (conflicts with " + store.ShortIDs(r.ConflictsWith, ", ") + ")"
}

func emitGraphContext(w io.Writer, event string) {
	output := hookOutput{
		HookSpecificOutput: hookSpecificOutput{
			HookEventName:     event,
			AdditionalContext: graphSnippet,
		},
	}
	_ = json.NewEncoder(w).Encode(output) // fail open: a hook must never break the user's session
}

// normalizeEvent canonicalizes a hook event name to a lowercase, separator-free
// token so "PostToolUse", "post-tool-use", and "post_tool_use" all match.
func normalizeEvent(e string) string {
	e = strings.ToLower(e)
	e = strings.ReplaceAll(e, "-", "")
	e = strings.ReplaceAll(e, "_", "")
	return e
}

func requestCodexCheckpoint(ctx context.Context, a *app, in hookInput) {
	if !filepath.IsAbs(in.CWD) || !state.CodexCheckpointDue(in.SessionID) {
		return
	}
	s, err := a.store()
	if err != nil {
		return
	}
	project := workspaceProject(ctx, s, in.CWD)
	if requested, _ := state.RequestCodexCheckpoint(in.SessionID, in.TurnID, project); requested {
		emitStopBlock(fmt.Sprintf("Before stopping, call mem_checkpoint with session_id=%q and turn_id=%q. "+
			"Give a title, what changed, and what to remember (learned), or set decline=true.", in.SessionID, in.TurnID))
	}
}

func stageReason(ccID string) string {
	return fmt.Sprintf("Before stopping, record session progress: compose a concise summary "+
		"(title, what happened, what to remember next time) and stage it with "+
		"`droids-mem session stage --session %s --title ... --what ... --learned ...`. "+
		"If nothing this session is worth recalling, run "+
		"`droids-mem session decline --session %s` instead.", ccID, ccID)
}

// emitStopBlock prints the Stop-hook block decision, which Claude Code and Codex
// share (ADR-0016 pt 2 checkpoint enforcement).
func emitStopBlock(reason string) {
	b, err := json.Marshal(struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}{Decision: "block", Reason: reason})
	if err != nil {
		return // fail open: a hook must never break the user's session
	}
	fmt.Println(string(b))
}
