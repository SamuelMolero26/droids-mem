# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

droids-mem is one Go binary that gives coding agents a scrubbed SQLite memory
store and a per-repo code graph, exposed over MCP (stdio or HTTP) plus an
operator CLI and TUI. Trust source and tests over this file when they disagree.

## Commands

Go toolchain per `go.mod` (1.26.3). Run from the repo root.

```sh
go build ./cmd/droids-mem
go test ./internal/store -run '^TestSave_ConcurrentDedupe$' -count=1   # single test
go test -v -race -shuffle=on -coverprofile=coverage.out ./...          # CI test command
golangci-lint run --timeout 5m                                         # required before calling a change done
```

Release/CI builds embed only a tree-sitter grammar subset; keep these tags when touching packaging:

```sh
go build -tags "grammar_subset,grammar_subset_typescript,grammar_subset_tsx,grammar_subset_javascript,grammar_subset_python,grammar_subset_swift" ./cmd/droids-mem
```

Formal verification (`formal/`, Lean 4.37.1 on PATH): Lean specs in
`formal/lean/*.lean` are paired with Go conformance tests behind the
`lean_conformance` build tag. `formal/verify.py` checks the specs and that every
test in its `REQUIRED` set exists and passes; `formal/mutations.py` checks that
known-bad mutations are rejected. When you add or rename a conformance test, update `REQUIRED`.

```sh
python3 formal/verify.py
python3 -u formal/mutations.py
go test -tags lean_conformance -run '^TestJudge_LeanConformance$' ./internal/store
```

E2E suites live in `cmd/droids-mem/*_e2e_test.go` and build a temp binary in
`TestMain`. Tests that touch state must set both `DROIDS_MEM_DB` and
`DROIDS_MEM_HOME`: the DB path does not follow `DROIDS_MEM_HOME`.

## Architecture

Layers; don't bypass them:

- `cmd/droids-mem/` — one `cmd_*.go` per Cobra command. Commands own CLI, host
  install/hooks and daemon lifecycle; output goes through `output.go`. No memory logic here.
- `internal/mcpserver/` — HTTP (`server.go`, bearer token, `/identity` HMAC
  proof) and stdio (`stdio.go`) transports serving the same 10 tools:
  `mem_save`, `mem_search`, `mem_context`, `mem_get`, `mem_corpus`, `mem_judge`,
  `mem_pin` (`tools.go`) and `graph_symbol`, `graph_package`, `graph_build_wait`
  (`graph_tools.go`). Agent responses are compact TOON text rendered by
  `store/render.go` and `graph/render.go` via `internal/toon`, not raw JSON.
- `internal/store/` — all memory business logic, shared by CLI, MCP and TUI.
  Agents get a project-bound view via `Store.ForProject`; operator handles are unbound.
- `internal/scrub/` — secret/PII redaction; embedded `spec.yaml` is the detector source of truth.
- `internal/db/` — SQLite open/pragmas, fresh DDL (`schema.go`), migration ladder
  (`migrations.go`, schema v16), scrub boot gate (`bootgate.go`).
- `internal/graph/` — code graph in its own per-repo DB under
  `~/.droids-mem/graphs/<hash>/graph.db`; never touches `mem.db`. Go edges are
  type-checked (`precision: resolved`); Python/TS/JS/Swift use gotreesitter
  (`syntactic`, heuristic).
- `internal/state/` (token, pidfile, session staging), `internal/share/` (git
  transport for the shared pool), `internal/tui/`, `internal/release/`.

### Save path (`store.Save`)

validate → scrub → resolve project → `BEGIN IMMEDIATE` → fingerprint check →
related lessons → insert → supersede → retention → commit.

- Only an exact fingerprint (`db.Fingerprint`: task_type, kind, title, learned)
  is a duplicate: it is skipped, or overwritten with `force`.
- Similar lessons are not skipped. `relatedConn` (`judge.go`) scores every lesson
  of the same project, kind and scope by character grams. It skips FTS on purpose,
  because the tokenizer misses some scripts. Matches are returned as `related` and
  recorded in `memory_pairs`. The agent resolves them with `mem_judge`
  (`compatible`/`conflicts`/`supersedes`/`unsure`; `supersedes` deletes the
  other lesson and needs `confirmed=true`). Unjudged pairs show up as
  `pending_reviews` in `mem_context`. Editing either lesson marks its pair stale.
- Recap eviction (`evictRecapsConn`) runs inside the same transaction. It is the
  only automatic deletion, and it never depends on what an agent read.

### Data-model invariants

- `memories` is the source of truth. `memories_fts` is external-content FTS5,
  kept in sync by AI/AD/AU triggers. Never write FTS directly in normal paths, and never
  `INSERT OR REPLACE` memories (rowid reassignment desyncs FTS); use `ON CONFLICT DO UPDATE`.
- `tags` is a space-delimited string, not JSON. Secret-like tags/identifiers are
  rejected, not rewritten.
- Schema changes move fresh DDL and a new migration rung together. Shipped rung
  SQL is frozen; index-changing rungs `DROP INDEX` before `CREATE INDEX`.
  `TestInit_FreshMatchesMigratedShape` guards the fresh and migrated shapes.
- Project binding: a Git checkout binds its lowercase main-checkout name to the
  repo's git common dir (`ResolveWorkspace`); `DROIDS_MEM_PROJECT` overrides it.
  `droids-mem bind [--force]` handles name collisions.

### CLI contract

Machine commands print JSON to stdout and an error envelope to stderr
(`{status, code, field?, message, retryable, suggestion?}`). Exit codes: `0` ok,
`1` runtime, `2` usage, `3` not found, `5` conflict/duplicate, `10` dry-run pass.
`serve --stdio` reserves stdout for JSON-RPC. DB opening is lazy: help and flag
errors must not create state.

## Conventions

- Keep it simple: handle only the important cases; add only small or necessary functionality.
- Locked deps: `modernc.org/sqlite` (pure Go, no CGO; don't swap to mattn),
  `mark3labs/mcp-go` (production use stays in `internal/mcpserver`).
- For line-delimited input with a skip-bad-rows contract, use
  `bufio.Reader.ReadBytes('\n')`, not `bufio.Scanner` (Scanner aborts on lines over 64KB).
- An intentional `return nil` on an error path needs `//nolint:nilerr` with a reason.
- `(ADR-00XX)` comments mark deliberate decisions, but `docs/` is gitignored,
  so the ADR files are not in the repo. Don't add new ADR citations to tracked files.

## Engineering practices

- **This is a shipped product.** 
- We handle ONLY the most important cases.
- We try to only add new functionality that is small (that is, simple and few lines of code) or absolutely necessary. If a change is not small or absolutely necessary, don't make it.
- OUR approach is always TDD driven but we use formal verification to test the crucial portions of our logic. 
- For ease of exploring the codebase and understanding code architecture use the `droids-mem graph`
- Use cc-skills-golang for best go practices


