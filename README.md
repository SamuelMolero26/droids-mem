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

Set up every supported agent tool on this machine:

```sh
droids-mem install --all
```

It looks for Claude Code, Codex and OpenCode, sets up the ones you have, and tells
you what it did:

```text
droids-mem is set up in 2 of 2 agent tools found.

  ✓ Claude Code  ready
  ✓ Codex        ready; if you have not trusted its hooks yet, open Codex and run /hooks; they are skipped until then
  - OpenCode     not found

Restart open sessions to start using it.
```

Run it again after you install another tool. When its output is piped it prints
JSON. To set up a single tool:

```sh
droids-mem install --host codex
droids-mem install --host opencode
```

For Codex, install also adds hooks for prompt recall, code graph guidance, and an
automatic recap after eight `apply_patch` calls in a bound project. Open Codex
and trust the hooks once with `/hooks`.

Install also lets Codex run every droids-mem tool without asking, so agents can
save on their own, `codex exec` included. That covers the tools that replace or
delete a memory. To be asked before one of them, add this to
`$CODEX_HOME/config.toml` (default `~/.codex/config.toml`):

```toml
[mcp_servers.droids-mem.tools.mem_judge]
approval_mode = "prompt"
```

To be asked before every tool that writes, set
`default_tools_approval_mode = "writes"` in `[mcp_servers.droids-mem]`. A
reinstall keeps your choice.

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

## MCP Tools

| Tool | Purpose |
|---|---|
| `mem_save` | Validate, scrub, deduplicate, and persist a lesson |
| `mem_search` | Search memories with BM25 and token-overlap ranking |
| `mem_context` | Load a two-tier context bundle and mint a session ID |
| `mem_get` | Fetch one complete memory by ID |
| `mem_corpus` | List the project's recent sessions, each opened with `mem_get` |
| `mem_judge` | Record whether two related lessons agree, conflict, or one replaces the other |
| `mem_checkpoint` | Save or decline the recap the Codex Stop hook asked for (stdio only) |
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
