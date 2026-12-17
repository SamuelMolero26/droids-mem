# droids-mem ↔ Claude Code session memory (ADR-0016)

Makes session memory **guaranteed**, not best-effort — driven by Claude Code
hooks, all handled natively by the `droids-mem` binary. **No shell scripts, no
`jq`.**

## Install

```
droids-mem install                       # merge hooks into ~/.claude/settings.json
cat hooks/session-memory.md >> ~/.claude/CLAUDE.md   # compose guidance for the model
```

`install` is idempotent and preserves your existing settings. Use `--project`
for `./.claude/settings.json`, or `--print` to preview the block. (To also give
the agent the `mem_*` tools, register the MCP bridge — see the main
[README](../README.md#session-memory-claude-code).)

## How it works

One binary command, `droids-mem session hook`, reads the hook JSON on stdin and
dispatches on `hook_event_name`:

| Event | Action |
|-------|--------|
| `PostToolUse` (Edit/Write/Bash/…) | bump the meaningful-change counter (intake gate, DB-free) |
| `Stop` | block once + ask the model to stage when work is unstaged (checkpoint) |
| `SessionEnd` | flush the staged summary if the gate passes; clear sentinels |
| `SessionStart` | flush orphaned summaries from crashed runs, then inject graph-first context |
| `SubagentStart` | inject the same graph-first context into built-in subagents |
| `UserPromptSubmit` | offer up to three relevant project memory titles with IDs, once each per session |

Composition (the model-judgment half of the intake gate) lives in
[`session-memory.md`](./session-memory.md) — added to your `CLAUDE.md` by the
install step above.

The lifecycle context comes from the single embedded
[`graph_snippet.md`](../cmd/droids-mem/graph_snippet.md). It directs supported
Go, Python, TypeScript, JavaScript, and Swift structural work through droids-mem before
source search, including lazy `ToolSearch` discovery, rebuild waits, degraded
result verification, and fail-open fallback when graph tooling is unavailable.

## Verify (manual — hooks run only in the Claude Code runtime)
1. Start a session; make ≥3 edits; end it.
2. `droids-mem recent-sessions` → your auto-summary appears (`origin=auto`,
   `task_type=claude_session`).
3. Save a memory with the Git repository name as its `task_type`. Start a new
   session in that repository and ask about the topic. A relevant memory can
   appear as a title and ID that the agent can open with `mem_get`.

## Notes
- The hook JSON field names (`session_id`, `cwd`, `prompt`, `tool_name`) follow the
  Claude Code hooks spec; verify against your version.
- Every hook path **fails open** — a memory hiccup never breaks your session.
- Automatic recall uses the Git repository from the hook working directory.
  Linked worktrees share the repository's memory bucket. Use `session stage
  --task-type <repo-name>` to save a session summary in that bucket. The hook
  is silent outside a Git repository. `session pull --floor` still exposes
  the manual relevance floor (default `0.3`).
- The hook drops common English and Spanish filler. An explicit issue reference
  such as `#232` looks up that reference in the project bucket. Other prompts
  use full-text search, with rare title matches and corroborating terms carrying
  more weight than common words.
