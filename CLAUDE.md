# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Build / test / run

All commands run from this directory (`droids-mem/`):

```
go build ./cmd/droids-mem           # single binary: CLI + serve + ensure-server
go run ./cmd/droids-mem <subcmd>    # run without building
go test ./...                       # all tests
go test -count=1 ./...              # bypass test cache
go test ./internal/store -run TestSave_DedupesByFingerprint  # single test
```

Frictionless startup (no env required):

```
droids-mem ensure-server   # ping /healthz, auto-spawn serve detached if down
droids-mem serve           # foreground MCP bridge
```

E2E suites live in `cmd/droids-mem/`:
- `e2e_test.go` — CLI end-to-end via built binary.
- `serve_e2e_test.go` — drives `droids-mem serve` over JSON-RPC on ephemeral port; covers auth, tool surface, session minting, dedupe, SIGTERM.

Both suites isolate `DROIDS_MEM_DB` and `DROIDS_MEM_HOME` per test.

## Runtime env

| Var | Default | Notes |
|-----|---------|-------|
| `DROIDS_MEM_DB` | `~/.droids-mem/mem.db` | Always override in tests |
| `DROIDS_MEM_HOME` | `~/.droids-mem/` | token, pid, log files |
| `DROIDS_MEM_PROJECT` | Git checkout name | Project the agent tools are bound to; required for HTTP and non-Git hosts |
| `DROIDS_MEM_MCP_TOKEN` | auto (see state pkg) | Bearer token for `/mcp` |
| `DROIDS_MEM_MCP_ADDR` | `127.0.0.1:7777` | Bind address (loopback by default; non-loopback logs a plaintext warning) |
| `DROIDS_MEM_MCP_ENDPOINT` | `/mcp` | `/healthz` + `/identity` always unauthenticated |

State dir layout: `mem.db` (0600), `token` (0600), `mcp.pid`, `mcp.log`,
`graph_last` (tool name; its **mtime** is the timestamp).

`droids-mem statusline` prints `droids-mem:<tool>` when `graph_last` is under
60 s old, nothing otherwise — a Claude Code `statusLine` segment that makes an
agent's code-graph use visible instead of silent. Both the MCP handlers and the
`graph` CLI leaves stamp it. Cosmetic only: write failures are swallowed.

`/identity?nonce=<n>` answers `{server, proof, version, pid, pid_proof}`. `proof` is
`HMAC-SHA256(token, nonce)` — ensure-server uses it to verify a listener holds
the token before reporting `already_running` (anti port-squatting).

`pid_proof` is a separate HMAC over `nonce:pid` under `HMAC(token,
"droids-mem/pid_proof")` — separate so older daemons still pass ensure-server,
derived key so a plain `proof` of nonce `N:pid` can't forge it. `uninstall
--all` SIGTERMs only when it matches the pidfile.

`ensure-server` uses that to **replace a stale daemon**: nothing else does, so
without it a daemon serves superseded code until reboot (`upgrade` replaces the
executable and returns). Any version difference counts, either direction — the
daemon should be the build the caller actually has. A `dev` caller always
replaces: every local build reports `dev`, so equal versions prove nothing
there, and one restart per call is the whole cost. It signals the *proven* PID
from `/identity`, never the pidfile, then spawns a replacement without waiting
for the drain: `http.Server.Shutdown` closes listeners before waiting on
in-flight connections, so the address frees in ms even when a live MCP stream
holds the drain open for the full `ShutdownGrace`. Reports
`{"status":"restarted","pid":…,"replaced":…}`. A live stream on the outgoing
daemon is closed when the grace expires; clients reconnect to the replacement,
which is already listening. A daemon proving no PID is reported
(`{"status":"already_running","stale":true}`), never signalled.

## Architecture

Single binary, layered. Don't bypass layers:

1. **`cmd/droids-mem/`** — cobra subcommands. One `cmd_*.go` per command; delegates to store, emits JSON via `output.go`. No business logic.
2. **`internal/mcpserver/`** — MCP bridge (`server.go` wires HTTP + auth, `stdio.go` the stdio transport for host-spawned servers (`serve --stdio` — no port/token; same instructions string on both transports, held to a measured 2048-char / 512-char-core budget by `TestInstructions_Budget`), `tools.go` defines the 6 memory tools, `graph_tools.go` the 3 code-graph tools). Operator commands (`list`, `schema`, `doctor`, `prune`) intentionally not exposed here.
3. **`internal/store/`** — all business logic shared by CLI and MCP. Key files:
   - `save.go` — validate → scrub → fingerprint → dedupe (2 layers) → insert; owns scrub *policy* (which fields, tag + identifier strict-reject, empty-after-scrub)
   - `search.go` — FTS5 MATCH queries
   - `context.go` — two-tier context bundle assembly (always + browse)
   - `doctor.go` / `inspect.go` — health checks (incl. growth warnings), introspection
   - `prune.go` — manual deletion + `--suggest-dupes` cluster discovery; never automatic
   - `eval_engine_test.go` — recall eval engine, test-only: scores paraphrase→memory fixture pairs against `mem_search`/`mem_context`; driven by `recall_benchmark_test.go`. Store code imports `internal/scrub` directly (no alias layer).
4. **`internal/scrub/`** — the scrub *engine*: `spec.yaml` (embedded declarative detector spec, single source of truth, pinned-hash version enforcement), `scrub.go` (single-pass collect → overlap-resolve → splice, windowed scanning), `entropy.go` (deterministic gate for usage-class detectors), `testdata/` (fixture corpus run by `scrub_test.go`, `[CUT]` defang convention). No store imports.
5. **`internal/db/`** — `db.go` opens connection + applies pragmas; `schema.go` holds raw DDL string.
6. **`internal/state/`** — `LoadOrCreateToken()` is the canonical bearer-token resolver. Owns all `~/.droids-mem/` file ops.
7. **`internal/graph/`** — native code-graph subsystem: per-repo symbol/call-edge index under `~/.droids-mem/graphs/<hash>/graph.db`, hybrid: Go (resolved, go/packages+CHA) + Python/TS/JS/Swift mapper (syntactic, gotreesitter, precision: syntactic). STILL `stale: true` = whole-graph fallback, `carried: true` + `stale_units` = per-unit degraded, `rebuilding` flag. Staleness-check-on-query via a `.go` count/size/max-mtime stamp; A stamp whose build already failed is **not** rebuilt again until the stamp moves — retrying identical broken source once per query burns a full `go/packages` load exactly when an agent queries most. The per-repo build lock is a 1-buffered channel, not a mutex: an abandoned cold build holds it until it lands, so waiting on it must be abandonable or every other caller's deadline is unenforceable — `acquireLock` takes an uncontended lock unconditionally and only a contended one respects ctx. Graph db handles are refcounted (`connEntry`): a rebuild landing mid-query retires the handle but cannot close it until the last caller releases, so `ensureFresh`'s returned `release` func must always be deferred. `<hash>` is `sha256(canonical repo path)[:6]`, and that path is **normalized to the module root** (nearest ancestor `go.mod`) — a subdirectory would otherwise key a second cache built from only that subtree while `meta.module` still named the whole module, silently under-reporting callers and `transitive_callers`. That channel lock lives on `Manager`, so it cannot see other processes; under stdio (one server process per agent session) N sessions each ran a full type-check of the same tree. Builds therefore also take a `flock` on `<dir>/.build.lock` and **re-check the on-disk stamp after acquiring it** — the re-check is what turns queueing into coalescing, and it reads the stamp straight off disk because the file was replaced by a *different* process. A successful build sweeps cache dirs nothing can reach: repo path gone (deleted worktree, temp dir), or a repo that no longer keys to that dir. The sweep never deletes what it cannot prove — an unopenable db, a missing `meta.repo`, or a `Stat` error that is not `fs.ErrNotExist` all mean keep. Shares NOTHING with the Memory model — no scrub, no dedupe, no retention, never mem.db. Consumed by `cmd_graph.go` (boot-gate bypassed — annotations don't inherit, each leaf carries the bypass) and `internal/mcpserver/graph_tools.go`. A call *into* a closure is not an edge; a call made *from* inside a closure is, attributed to the enclosing declaration.
   - Agent cheat-sheet: `graph_package`/`graph_symbol` accept dotted/slash/bare/dir packages; bare/`Class.method`/full qname symbols work.
   - Package examples: `internal/store`, `internal/graph`, `store`, `.` all resolve; Python `pkg.mod` dotted path.
   - `DEFAULT_WEIGHTS` / module-level constants never resolve — `rg` them.
   - `tests/`, `__pycache__/`, `*.ipynb` excluded (ADR-0034 7a) → `transitive_callers` understates; `rg tests/` to verify.
   - `precision: syntactic` + `syntacticHint` = heuristic edges — treat as approximate.
   - Fence is ```python for Python symbols; `doc` empty on mapper languages.
   - Swift: own tags + call queries (gotreesitter's builtin finds types only; its FactCalls returns 0 for Swift). `Tests/`, `*Tests.swift`, `Pods/`, `Carthage/`, `DerivedData/` excluded; exported = not `private`/`fileprivate`; overloads share one qname. Parse-error recovery can drop a file's later symbols (~80% func recall on an AppKit app; SwiftUI/result builders worse) and one file can parse for seconds — each parse is capped at 2 s, skip-and-count.

## Data model invariants

- `memories` is source of truth. `memories_fts` for `MATCH` + `rank` only — never filter or join on it.
- FTS sync via 3 triggers (AI/AD/AU). Direct inserts to `memories_fts` are bugs.
- `tags` — space-delimited string, NOT JSON (FTS5 tokenizes on whitespace).
- `updated_at = created_at` set in code on insert. CHECK constraint enforces `updated_at >= created_at` at DB layer. Never `DEFAULT 0`.
- **Index-changing migration rungs must `DROP INDEX` before `CREATE INDEX`.** `CREATE INDEX IF NOT EXISTS` is a no-op against an index that already exists under a different column definition — an upgraded DB silently keeps the old shape while a fresh DB gets the new one, same `user_version`, nothing errors. `internal/db/migrations.go` and `internal/db/schema.go` must move in lockstep, and the drift guard (`TestInit_FreshMatchesMigratedShape`) must compare index *definitions* via `pragma_index_xinfo`, not names or `sqlite_master.sql` text (which differs by whitespace and `IF NOT EXISTS` between the DDL and migration paths).

## Dedupe (save)

Only an exact identity skips a save:

- **Fingerprint** — SHA-256 of `task_type`, `kind`, and the ordered words of `title` and `learned` (`db.Fingerprint`; only ASCII case, spacing and trailing punctuation are ignored). Excludes `what` by design. Exact match → skip (or overwrite if `force=true`).

A similar lesson never skips. The save returns up to three `related` rows (same project, kind and scope; every row, scored by shared character trigrams over the smaller `title+learned`, floor 8/20, no upper cutoff) and records them in `memory_pairs`. The agent judges them with `mem_judge`; `supersedes` requires `confirmed` and hard-deletes the predecessor. Editing or deleting either row drops the pair (triggers).

The check, insert and pair writes share one `BEGIN IMMEDIATE` transaction.

The persisted authored payload (`title + what + learned + tags`) is capped at
6 KiB after trimming and scrubbing. New writes reject over-cap content with a
retryable structured error. Shared-pool imports are accepted regardless and
bounded only by per-field caps — nothing on the wire can prove a row predates
the cap. `doctor` warns about oversized rows; a `supersedes`/`force` save
replaces one and goes through the cap.

## Context bundle

Two-tier model. No `--limit` flag; retrieval priorities are hardcoded and the
final encoded transport response never exceeds 40,000 bytes.

**Always tier**:
- `last_session` — latest `session_summary` for `task_type` (optional)
- `user_rules[]` — newest rules first; orient/refresh prioritize the newest 5

**Browse tier**:
- rule stubs — the next 10 `user_rule` rows after the always-tier 5, title-only, listed first; older rules count in `omitted_by_kind`
- ranked `error_resolution` and `task_pattern` memories (orient: ≤10 each with
  snippets; deep: ≤5 each with full bodies when they fit)

Selection is two-phase inside one `BEGIN DEFERRED`: bounded metadata/stubs first,
then bodies only for selected IDs. Bodies are upgraded in priority order using
the final encoded JSON size, so escaping cannot bypass the limit. A body that
does not fit remains a stub; candidates that do not fit at all are counted in
`omitted_count` and `omitted_by_kind`. `stubbed_count` and `reason` disclose
budget effects. Recover stubs with `mem_get`; recover omissions with
`mem_search` then `mem_get`.

Each project retains five personal manual session summaries and 30 personal automatic
session summaries. Automatic retention evicts older summaries from the same session
first, then the oldest remaining summaries. Shared summaries are outside both limits.

## CLI contract

- All output: JSON to stdout. Errors: JSON to stderr.
- Exit codes: `0` ok, `1` runtime, `2` usage, `3` not found, `5` conflict/duplicate, `10` dry-run pass.
- All flags long-form. No short aliases in V1.
- `--dry-run` on `save` → structured JSON + exit `10`.
- Error envelope: `{status, code, field?, message, input?, retryable, suggestion}`.

## Project binding

Agent tools and the prompt hook see one project, chosen by the host, never by a
tool argument. For stdio and hooks it is the main checkout's lowercase name,
claimed by the first Git common directory that opens it (`meta` key
`project.root.<name>`). Existing rows do not block the claim: an upgrade or a
shared-pool import must never lock users out of their own memories. A second
same-name repository is refused until the operator runs `droids-mem bind
--force`, which is CLI-only so an agent cannot grant itself access.
`store.ProjectSlug` turns names that are not slugs into one (`My App` ->
`my-app`), and bound agents may pass either form. Operator commands stay strict.

## MCP contract

9 tools: `mem_save`, `mem_search`, `mem_context`, `mem_get`, `mem_corpus`, `mem_judge` (memory) + `graph_symbol`, `graph_package`, `graph_build_wait` (code graph — signatures-first, agent passes `repo` = absolute project root). Stdio adds `mem_checkpoint`, which saves the recap that the Codex Stop hook requested: Codex's sandbox blocks `droids-mem session stage`. It stores an `auto` recap, and a call without a matching request is refused.

- Agents see 8-character memory ids (`store.ShortID`, applied to every tool payload in `toolJSONBounded` and to the prompt hook): a full id costs ~33 tokens, a short one ~13. `mem_get`, `mem_judge` and `supersedes` accept both forms and resolve inside the bound project; an ambiguous one is refused, never guessed. Storage, operator CLI output and `prune` keep full ids.
- `mem_context` and `mem_search` answer in tables (`store/render.go` over `internal/toon`, shared with the graph): one header per table, all-empty columns dropped, `age_days` instead of a timestamp. The CLI and the other memory tools stay JSON. Tool results are cached once and re-read every turn, so size matters more than count; tool definitions must stay byte-stable, since changing one invalidates the whole cache.
- `mem_context` mints `session_id` (stateless server — agent stores and reuses it).
- Tool arguments are validated against each tool's input schema before the handler runs (`WithInputSchemaValidation` + `WithStrictInputSchemaDefault`): unknown keys and fractional integers are rejected as tool errors (`input schema validation failed: ...`); integer fields accept integral encodings (`5`, `5.0`, `5e0`).
- Auth: `Authorization: Bearer <token>` on every `/mcp` request. Stdio transport (`serve --stdio`) has no port/token — the pipe is private to the spawning host; same tool surface and instructions. Claude Code shows the model only the first 2048 chars of `instructions` (measured), so rules past that never land: keep the numbered core loop in the first 512 chars and the whole string under 2048.
- `*store.ValidationError` → MCP tool error `{error, field, message}`; other runtime errors → structured envelope `{status, error, message, retryable, suggestion}` (dominant case: transient `BEGIN IMMEDIATE` write-lock timeout).
- SIGTERM → `http.Server.Shutdown` (10 s grace) → `db.Close`.

## Consumer pattern (convention, not enforced)

Intended flow: only the Root agent writes to `droids-mem` — sub-agents get no MCP tools and consume the context Bundle injected by Root, which runs `mem_context` first, threads `session_id` through the run, then fans out `mem_save` calls in Rollup. This is a *convention*, not a runtime control: nothing gates writes by caller. `internal/mcpserver/tools.go` instructs every connected agent to save proactively, and `install --all` registers the bridge at `claude mcp add --scope user`. The 4-kind enum (`session_summary`, `task_pattern`, `error_resolution`, `user_rule`) is frozen — no `observation` kind.

## Dependencies (locked)

- `modernc.org/sqlite` — pure Go, FTS5, no CGO. Do not swap for `mattn/go-sqlite3`.
- `github.com/oklog/ulid/v2` — IDs.
- `github.com/spf13/cobra` — CLI.
- `github.com/mark3labs/mcp-go` — MCP SDK. Used only by `internal/mcpserver`.

## Reference docs

This file is the design reference that ships with the repo — the rationale for
every locked decision is stated inline above, not deferred to another document.

Some code comments still carry `(ADR-00XX)` parentheticals. Those annotate real
decisions, but the ADR files are **not in the repo** (`/docs/` is gitignored, so
they exist only on a maintainer's machine). Treat such a citation as a bare
marker that a decision was deliberate — never as something to go read, and never
as grounds to assume the doc says more than the surrounding code and this file
already say. Do not add new ADR citations to tracked files.

The same applies to `future.todo`, `CONTEXT.md`, and `files/` — all local only,
none tracked.

## Engineering practices

- **This is a shipped product.** 
- We're a startup. You're probably used to writing enterprise code - code that tries to handle every possible edge case and has fallbacks for everything. That's not how we do things around here: our number one rule is to keep things simple. We handle ONLY the most important cases.
- We try to only add new functionality that is small (that is, simple and few lines of code) or absolutely necessary. If a change is not small or absolutely necessary, don't make it.

- Use cc-skills-golang for best go practices

- **Before calling a change done, run `golangci-lint run --timeout 5m`** — not
  just `go test ./...` + `go vet ./...`. Linters catch what the compiler and
  tests don't: `nilerr` (returning `nil` in a block guarded by a non-nil error
  — note it fires even when the error isn't bound to a named var, and even on
  the direct `if json.Unmarshal(x) != nil { return nil }` shape), `gosec`
  (G304 file-inclusion, G301/G306 perms), etc. An intentional `return nil` on
  an error path (e.g. skip-and-count a bad row) needs `//nolint:nilerr` with a
  reason, never a silent suppression.
- **Streaming a line-delimited input with a "skip bad rows, never abort"
  contract → use `bufio.Reader.ReadBytes('\n')`, not `bufio.Scanner`.**
  Scanner aborts the whole stream via `sc.Err()` on any line over its 64KB
  token cap, which a crafted/oversized line can trigger to defeat exactly that
  per-line resilience guarantee; Reader grows to any line length so a bad line
  stays a per-line failure. (Learned building `import`.)
