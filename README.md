![droids-mem logo](assets/droids-mem-logo.png)

# droids-mem

droids-mem gives coding agents persistent local memory and a code graph from one
binary. Memories live in SQLite with FTS5; no vector database, API key, or
external service is required.

## Install

### Homebrew (macOS and Linux)

```sh
brew tap samuelmolero26/tap
brew install droids-mem
```

### Install script (macOS and Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/SamuelMolero26/droids-mem/main/install.sh | sh
```

The script downloads the release for `darwin` or `linux` on `amd64` or `arm64`,
verifies its published SHA-256 checksum, and installs it to `/usr/local/bin` or
`~/.local/bin`. Set `DROIDS_MEM_VERSION` to a `v`-prefixed release tag or
`DROIDS_MEM_PREFIX` to another install directory.

Release binaries also carry SLSA provenance attestations:

```sh
gh attestation verify "$(command -v droids-mem)" --repo SamuelMolero26/droids-mem
```

## Connect an Agent

For Claude Code, install the lifecycle hooks, user-scoped MCP registration, and
managed guidance block:

```sh
droids-mem install --all
```

For Codex or OpenCode, register the MCP server with that host:

```sh
droids-mem install --host codex
droids-mem install --host opencode
```

These integrations use MCP over stdio. The host starts and stops the process, so
there is no daemon, port, or bearer token to manage.

## Quick Start

Use one stable, lowercase `task_type` for each project or workflow:

```sh
droids-mem save \
  --task-type example-project \
  --kind error_resolution \
  --title "Retry transient write locks" \
  --what "Concurrent writes returned SQLITE_BUSY" \
  --learned "Retry the write after a short backoff" \
  --tags "sqlite retry"

droids-mem search --query "database busy" --task-type example-project
droids-mem context --task-type example-project
droids-mem tui
```

The four memory kinds are `error_resolution`, `task_pattern`, `user_rule`, and
`session_summary`. Run `droids-mem <command> --help` for flags and examples.

### Project binding for agent hosts

In a Git repository this is automatic. The first time stdio or the prompt hook
runs in a checkout, it binds the project named after the main checkout
(lowercase) to that repository, including memories that already exist. Linked
worktrees share the binding. Characters a project name cannot hold become `-`,
so `My App` is `my-app`.

A different repository with the same name cannot claim it. If the project
belongs to the other checkout, for example after moving it, take it over and
restart the agent host:

```sh
droids-mem bind           # show the binding and its memory count
droids-mem bind --force   # move the project to this repository
```

For a non-Git workspace, or a checkout whose name differs from its project
slug, set `DROIDS_MEM_PROJECT` in that project's host environment and restart
the server. It takes precedence over Git; do not set it globally across repos.

```sh
DROIDS_MEM_PROJECT=billing droids-mem serve --stdio
```

For HTTP, set `DROIDS_MEM_PROJECT` on the daemon. All clients of that daemon
share its project; use separate stdio processes for different workspaces.
Without a binding, scoped operations fail and the prompt hook stays silent.
`mem_search(all_projects=true)` still allows explicit, read-only discovery. It
does not switch projects or grant `mem_get` access.
CLI and TUI operator commands retain their existing project selection.

### Pin what must not be lost

`mem_context` shows the 5 newest user rules in full, so an older one can slip to
a title. Pin it to keep it in those 5. Ask your agent to pin it (`mem_pin`), or do
it yourself:

```sh
droids-mem pin mem_...     # a user rule, or a session recap to keep for good
droids-mem pin             # list the pinned memories
droids-mem unpin mem_...
```

Each project keeps its newest 30 session recaps. Past that, older recaps of a
session that has a newer one go first, then the oldest. Pinned recaps, lessons
and rules are never deleted automatically.

### Rules for a specific skill (optional)

`mem_context` shows the newest user rules, which may not include the one a skill
needs. Assign a rule to a project skill, after reading both:

```sh
droids-mem skill-rules review .opencode/skills/audit/SKILL.md mem_...   # prints the rule and a ticket
droids-mem skill-rules judge .opencode/skills/audit/SKILL.md mem_... TICKET applicable \
  --text "Use real fixtures."                                           # what the agent will see
```

Editing the rule or the skill file withdraws the approval until you review it
again; `refresh` lists such rules in `needs_review`. Approvals follow the exact
skill text, so switching branches or using another worktree keeps them. If two
worktrees have different versions of a skill, only the last one reviewed holds
the approval.

The agent sees only the instruction, not the story behind it. All rules of one
skill share 160 bytes (about 40 tokens), so `--text` is needed for any rule that
is long. An approval that does not fit is refused. Two rules recorded as
conflicting are never shown together: approving the second is refused, and if the
conflict is found later, both wait in `needs_review`. Nothing else drops an
approved rule. Mentioning a skill by name does nothing, and `droids-mem install`
sets up neither host.

**OpenCode 2:** copy [`adapter.js`](integrations/opencode/adapter.js) into the
project's `.opencode/plugins/`. It places the rules next to the skill text, once
per chat, and does not save them in the transcript. Approvals are read again at
each prompt, so a withdrawn rule also leaves the earlier messages. Rules waiting
for a new review are named in the OpenCode log.

**Claude Code:** add two lines to the skill's `SKILL.md`, then review the rules,
because this edit changes the skill text:

```markdown
---
name: audit
description: Review smoke tests.
allowed-tools: Bash(droids-mem skill-rules inject *)
---
Use real fixtures. Report risks without editing files.

!`droids-mem skill-rules inject "${CLAUDE_SKILL_DIR}" 2>/dev/null || true`
```

Keep the `allowed-tools` line: without it Claude Code refuses to load the skill.
The redirect keeps lookup and review notices out of the Claude prompt. Claude
Code saves the rule in the transcript, so a rule withdrawn mid-session stays
there until the session is compacted or ends.

**Other hosts**, Codex included, have no automatic delivery and show the command
as plain text. Read the rules there with `droids-mem skill-rules refresh`.

## MCP Tools

| Tool | Purpose |
|---|---|
| `mem_save` | Validate, scrub, deduplicate, and persist a lesson |
| `mem_search` | Search memories with BM25 and token-overlap ranking |
| `mem_context` | Load a two-tier context bundle and mint a session ID |
| `mem_get` | Fetch one complete memory by ID |
| `mem_corpus` | List the project's recent sessions, each opened with `mem_get` |
| `mem_judge` | Record whether two related lessons agree, conflict, or one replaces the other |
| `mem_pin` | Keep a user rule in every context, or a session recap for good; `pinned=false` undoes it |
| `graph_symbol` | Return one symbol's source, callers, callees, and blast size |
| `graph_package` | List exported signatures for a package or directory; use `.` for a bounded repository overview |
| `graph_build_wait` | Wait for a repository graph to become fresh |

The graph tools require an absolute repository path. They are signatures-first:
neighboring symbols are compact stubs, while the requested symbol includes its
source.

## Code Graph

Query a package before drilling into a symbol or checking its callers:

```sh
droids-mem graph package internal/store --repo "$PWD"
droids-mem graph package ./internal/store --repo "$PWD"
droids-mem graph package . --repo "$PWD"
droids-mem graph symbol Store.Save --repo "$PWD" --direction up --depth 3
```

An explicit path such as `./internal/store` uses only files directly in that
directory if they contain any indexed non-test symbol, exported or not.
Otherwise it searches that directory and its descendants.

| Languages | Precision | Meaning |
|---|---|---|
| Go | `resolved` | Type-checked call edges and resolved interface dispatch |
| Python, TypeScript, JavaScript, Swift | `syntactic` | Tree-sitter name resolution; callers and callees are approximate |

Read each response's `precision`, `hint`, and `freshness` before relying on it.
Mapper test files and notebooks are not indexed, so `transitive_callers` can
undercount. A `stale` graph serves the last complete index;
`carried` marks a unit whose prior edges were retained. Verify critical findings
against source when either appears.

## Architecture

![droids-mem architecture](assets/architecture.png)

Agents reach the memory store and code graph through the MCP bridge; operators
use the CLI. Both share `internal/store`, which scrubs before writing to
SQLite. The code graph keeps its own per-repo index and never touches `mem.db`.

## Data and Safety

The default database is `~/.droids-mem/mem.db`; set `DROIDS_MEM_DB` to move it.
Memories default to `personal`. Sharing requires an explicit publish action in
the TUI, which writes selected memories to a git-tracked pool. A teammate who
already pulled a published copy keeps it even if the source is later unshared.

Before storage, droids-mem redacts supported secrets and PII from `title`,
`what`, and `learned`. Matching tags and identifiers are rejected rather than
silently rewritten. An exact duplicate is skipped unless the caller explicitly
forces a correction. A similar lesson is saved and returned as `related`, for the
agent to judge with `mem_judge`; a confirmed replacement deletes the old one.

## TUI

```sh
droids-mem tui
```
![droids-mem tui](assets/tui.png)

## graph ui

```sh
droids-mem graph ui
```

![droids-mem graph tui](assets/graph-ui1.png)
![droids-mem graph tui](assets/graph-ui2.png)


## Operations

```sh
droids-mem doctor             # Check and repair the index; estimate mem_context tokens
droids-mem upgrade            # Upgrade a non-Homebrew installation
brew upgrade droids-mem       # Upgrade a Homebrew installation
droids-mem serve --help       # Manual HTTP or stdio MCP operation
droids-mem --help             # Complete command list
```

## License

[MIT](LICENSE). See [CHANGELOG.md](CHANGELOG.md) for release history and the
[Releases page](https://github.com/SamuelMolero26/droids-mem/releases) for
prebuilt binaries.
