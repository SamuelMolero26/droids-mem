# Changelog

All notable changes to droids-mem are documented here.

Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed
- **`mem_context` sends less.** The default mode lists lessons by title, without a
  120-character cut of the story behind them: it never held the lesson, and it was
  about 30% of the response. Deep mode returns each lesson in full, also without
  the story. `mem_get` still opens everything. Refresh no longer repeats the
  pending reviews. The `what` and `snippet` fields are gone from
  `droids-mem context` output.
- **Each project keeps its newest 30 session recaps.** Hand-saved recaps were cut
  to 5 per project, and automatic ones to 30 across all projects, so a busy
  project deleted the recaps of a quiet one. When a project passes 30, older
  recaps of a session that has a newer one go first, then the oldest. Opening a
  recap no longer protects it: agents often use one from its search preview, which
  was never counted. Use `droids-mem pin` to keep one for good.
- **`mem_corpus` lists only the current project's sessions.** Each carries the
  `id` that `mem_get` opens. The cross-project counts are gone from this tool,
  and a host without a project gets `project_unbound`. Use
  `mem_search(all_projects=true)` to look across projects.
- **`graph_symbol` no longer lets tests hide production callers.** Test functions
  used to fill the 50-row cap: a `direction=up depth=3` query on a well-tested
  function could show 5 of its 36 production callers. Test callers are now
  reported on one line, by name or by count per file. The `no_tests` option is
  gone from the MCP tool, and `--no-tests` has no effect.
- **`transitive_callers` no longer counts the function itself** when it is part of
  a call cycle.
- **`mem_context` and `mem_search` answer agents in compact tables.** Field names
  appear once per table instead of on every row, and age is `age_days` instead of
  a unix time. With the shorter ids, a default bundle costs 26-39% fewer tokens
  on four real projects. The CLI still prints JSON. Graph hints are shorter too.
- **Memory ids shown to agents are 8 characters.** A default `mem_context` bundle
  is up to 16% smaller in tokens. Every tool still accepts full ids, and an id
  that matches two memories is refused with both full ids. Stored ids and CLI
  output are unchanged.
- **Cross-project search no longer suggests a refused call.** With
  `all_projects=true`, `mem_search` now says that `mem_get` opens only the bound
  project's results.
- **Existing memories open by default after the project-isolation upgrade.** The
  first Git checkout with a project's name claims it, whether or not it already
  has memories. A second repository with the same name is refused; the new
  `droids-mem bind --force` moves the project to it. Folder names such as
  `My App` map to a valid project (`my-app`), and agents may pass either form.
- **Related lessons work beyond English.** They are matched on character
  trigrams of `title` and `learned`, measured against the shorter of the two,
  so other scripts, word forms and long rewrites are found. Search re-ranking
  now counts words in any script.
- **`mem_context` lists at most 15 user rules** (5 with bodies, 10 titles).
  Projects with many rules no longer crowd out every other lesson; the rest are
  counted in `omitted_count` and found with `mem_search`.
- **`mem_context` in `refresh` mode says when rules are hidden.** It returns the
  newest 5 and now counts the rest as omitted instead of dropping them silently.
  The CLI's `reason` no longer blames the response budget for the rule cap.
- **Smaller MCP surface.** Shorter tool descriptions, and `mem_get` and
  `mem_context` no longer send internal telemetry fields.
- **Similar lessons are no longer skipped.** The 0.85 near-duplicate skip is
  gone: a save returns up to three `related` lessons, and the new `mem_judge`
  tool records them as compatible, conflicting or superseding. Conflicts are
  flagged on search, context, get and prompt recall (schema v13).
- **Exact dedupe now respects word order.** "Use tabs not spaces" and "Use
  spaces not tabs" no longer share a fingerprint. Existing rows are rekeyed on
  first open (schema v12); no row is removed.

### Removed
- **The unused `archived_memories` table is dropped on first open** (schema v14).
  No release ever stored anything in it. A replaced or evicted memory is
  deleted for good, as before.

### Added
- **User rules can be assigned to a project skill.** `droids-mem skill-rules`
  reviews, judges and reads them. Approved rules follow the skill when you attach
  it or the model picks it: in OpenCode through an opt-in adapter, in Claude Code
  through a `skill-rules inject` line in `SKILL.md`. They sit next to the skill
  text, so they never make the provider reprocess a long chat. `judge --text`
  stores the short instruction the agent sees; the rules of one skill share 160
  bytes, and an approval that does not fit is refused. Editing the rule or the
  skill withdraws the approval, and in OpenCode the rule also leaves the earlier
  messages at the next prompt. Two rules recorded as conflicting are never shown
  together. `refresh` lists withheld rules in `needs_review` (the first 10, with a
  total), so a missing rule is never silent. Approvals follow the exact skill text: they survive
  branch switches, are shared by worktrees with the same text, and stay separate
  for packages that each have a skill at the same path. Nothing is assigned or
  installed automatically (schema v15).
- **Rules and session recaps can be pinned.** Ask an agent to pin one (new
  `mem_pin` tool) or run `droids-mem pin ID`. A pinned user rule takes the first of the 5 full
  rules of every `mem_context`, however old it is, and a pinned session recap is
  never deleted automatically. Each project can pin 5 of each. A pin survives
  edits and moves to the memory that replaces it; `prune` skips pinned memories
  unless one is named with `--id`. `droids-mem pin` lists them and `unpin ID`
  removes one. An agent can only pin in its own project, sees pinned rules marked
  in `mem_context`, and cannot replace a pinned one without confirming through
  `mem_judge` (schema v16).
- **`doctor` shows what memory costs.** `context_tokens_est` estimates the tokens
  one default `mem_context` call adds, per tier, for the five costliest projects,
  and warns above 10,000.
- **The TUI can filter by project.** Pressing `p` opens a picker over all
  projects in the corpus: scroll with the arrows or type to filter, `enter`
  selects, `esc` cancels. It applies in both list and live search; the active
  project shows as a chip by the search box and `esc` clears it like the scope
  filter. Recent sessions no longer get displaced by other projects' newer rows.
- **Swift repos now get a code graph.** `.swift` files are indexed by the
  syntactic mapper tier alongside Python/TS/JS: types, protocols, methods,
  initializers, extensions (nested under the extended type) and member
  properties, plus call edges resolved through the existing ladder.
  SwiftPM `Tests/`, `*Tests.swift`, `Pods/`, `Carthage/` and `DerivedData/`
  are excluded. Edges are heuristic (`precision: syntactic`), and files with
  parse errors can lose later symbols. Every mapper parse is now capped at
  2 s; a file that exceeds it is skipped and counted.
- **Claude Code sessions and built-in subagents now receive graph-first
  lifecycle context.** Install manages a `SubagentStart` hook alongside
  `SessionStart`; both emit the same embedded guidance to select hidden or
  pending graph tools with `ToolSearch`, wait for graph rebuilds, verify
  degraded results against source, and fall back safely when graph access
  fails. Session-start orphan recovery is unchanged.
- **Memory writes and context delivery now have explicit attention budgets.**
  New saves cap the combined authored payload at 6 KiB, while `mem_context`
  keeps encoded responses under 40,000 bytes through deterministic stubs and
  categorized omissions with `mem_get` / `mem_search` recovery paths. Context
  loading selects bounded metadata before fetching only the bodies that fit.
  Shared-pool imports stay bounded by per-field caps only, so pre-cap memories
  survive import; `doctor` counts rows over the cap, and a `--supersedes` save
  shortens them.

### Changed
- **MCP memory tools now use a host-bound project.** Stdio and prompt recall
  recognize Git worktrees. Set `DROIDS_MEM_PROJECT` for HTTP, legacy data
  without a binding, or ambiguous checkout names. Unfiltered MCP search now
  defaults to the bound project; `all_projects=true` is explicit discovery.
- **Graph freshness is per file, not per repo.** Editing one file used to mark
  every graph answer `stale` until a 3-4 s whole-module rebuild landed, even
  answers from untouched files. graph.db now stores a per-file census; results
  whose file changed since indexing carry `changed: true` (symbol, callers,
  callees, package rows) and freshness lists `changed_files` (capped, with a
  total). `stale` now means only that the current source failed to build and
  the previous index is served — what the tool docs always claimed.
- **`graph_build_wait` waits 30 s by default (was 10 s).** A cold build of a
  ~1M-LOC Go tree takes ~14 s, so the old default timed out on large repos.
  Still under the ~60 s cap some MCP hosts apply to a tool call.
- **Session start routes to `mem_context` with a query.** The core loop sent
  agents to `mem_search` at task start, which surfaced a standing `user_rule`
  in only 6% of queries under load. Task start now calls `mem_context`
  (`task_type` = repo name, `query` = task); `mem_search` covers topic shifts
  (#216).
- **Smaller always-sent prompt.** Server instructions shrink 1938 → 1309 chars
  and the eight tool definitions 13.8 KB → 8.9 KB (−36%), with the same rules
  and output semantics. Graph degradation (`stale`, `carried`, `stale_units`)
  is no longer explained up front: responses already carry a hint when it
  happens, and the `stale_units` line now states its consequence.

### Removed
- **Threshold-tuning log.** `DROIDS_MEM_TUNING_LOG` and its `tuning.jsonl`
  append log are gone; it was an internal-only diagnostic. An existing
  `tuning.jsonl` in the state dir is left untouched.

### Fixed
- **Large user rules keep their text in `mem_context`.** The size limit counted
  every `<`, `>` and `&` as six bytes, so rules full of them lost their text in a
  response far below the limit. Rules are now filled in before the session recap,
  and a text that does not fit no longer hides later ones that do.
- **`mem_get` and the CLI send `<`, `>` and `&` as they are**, not as `\u003c`
  escapes that cost six times as much.
- **A blank filter no longer means "everything".** `prune --kind <kind>
  --task-type "$UNSET" --apply` deleted that kind from every project. `prune`,
  `list` and `search` now refuse a blank `--task-type`, `--kind` or `--id` with
  exit code 2. Omit the flag to leave the filter off.
- **`list --task-type` accepts any casing or padding of a project name.** It
  matched only the stored lowercase form, so `AuditRepo` listed nothing.
- **The CLI's `task_type_hint` breaks ties by age.** When `my-repo` and `my_repo`
  held the same number of memories, the hint always favored the hyphen, even
  when the other spelling came first. It now points at the older one.
- **A force-save can no longer overwrite another project's matching
  fingerprint.** Schema v11 scopes uniqueness to project and kind without
  changing existing memories. Upgrade all writers before sharing the upgraded
  database. The migration cannot reconstruct previously overwritten text.
- **Long TUI header, search and footer rows no longer wrap.** A long query or
  status message made the frame taller than the terminal and pushed the header
  off the top. Each row is now one line, cut at the right edge.
- **`graph_package` and `graph package` now accept `.` and `./dir`.**
  `.` shows root signatures and a bounded list of source areas. `./dir`
  resolves that exact repository-relative directory without falling back to
  a similarly named package elsewhere (#230).
- **A timed-out `graph_build_wait` no longer lists every file as changed
  after an upgrade.** While the cold build replacing a graph from an older
  binary ran, the timeout response qualified that old graph against the
  current files. It now reports no graph yet, the way queries already treat it.
- **Edits under `testdata/` or a nested Go module no longer rebuild the
  graph.** The stamp walk counted directories `packages.Load("./...")` never
  loads, forcing full rebuilds that produced an identical graph. The mapper
  walk follows the same scope. A nested `go.mod` is still in scope when the
  root has no `go.mod` or uses a `go.work`.
- **The graph viewer shows "Page not found" for a malformed or unknown URL
  hash** instead of failing silently or staying on "Loading…".
- **MCP tools validate arguments against their input schema.** Unknown keys
  (e.g. `dryRun` for `dry_run`, which used to save for real), missing required
  fields and out-of-range values are tool errors naming the field.
- **Resizing the terminal no longer blanks the TUI detail pane** or leaves
  text from the previous size on screen.
- **Integer arguments accept `5.0` and `5e0`** and reject fractional values.
- **`scope` docs state the real default, `personal`.** The `mem_save` schema,
  `save --scope` help, `droids-mem schema` and the invalid-scope suggestion
  still said `shared`, so agents skipped `scope` expecting to share and the
  memory never reached the share pool. Runtime behavior is unchanged (#210).
- **The TUI no longer crashes in terminals under 9 rows**, and no longer
  scrambles when a title or typed text holds flag or joined emoji or invisible
  characters, or wraps rows with wide (CJK) characters.
- **The TUI delete prompt always shows `[y/N]`.** A long title pushed it off
  screen while `y` still deleted.
- **Failed session-summary flushes no longer delete staged recovery state.**
  Staging validates and scrubs before replacing an earlier checkpoint; legacy
  over-cap shared rows remain importable and are surfaced by `doctor`.
- **`task_type_hint` no longer redirects the established slug to a stray.**
  Saving under the majority spelling (`droids-mem`, hundreds of rows) while a
  stray variant existed (`droids_mem`, a handful) told the agent to switch to
  the stray. The hint now fires only when the saved slug is the minority.

## [1.3.0] — 2026-09-30

Headline: a browser viewer for the code graph, leaner `mem_search` and
`graph_symbol` responses, MCP instructions that fit what hosts actually show,
and one-command setup for Codex and OpenCode. This section lists what changed
since `1.3.0-beta.1`; upgrading from `1.2.1`, read that section too.

**Breaking:** default `search`/`mem_search` rows are compact (see Changed), and
the `pinned`, `review_after` and `needs_review` fields are gone from all JSON
output (see Removed). The database migrates to schema v10 on first open.

### Added
- **`droids-mem graph ui`: a browser viewer for the code graph.** Served by the
  existing daemon on loopback behind a time-limited key, it shows the same graph
  agents read through `graph_symbol`/`graph_package`: a package map with
  drill-down to symbols, a three-pane Symbol page (called by, source, calls),
  a Flow view, search and entry points.
- **`install --all` also registers detected Codex and OpenCode hosts** and
  skips absent ones; `uninstall --all` reverses it. One failing host no longer
  aborts the rest.
- **Install writes code-graph guidance for the agent.** `install --all` appends
  a code-graph block to `CLAUDE.md`, and `install --host codex|opencode
  --project` to `./AGENTS.md`, creating the file when missing and only after the
  host config succeeded. A `--project` install at a git root also starts one
  detached `graph index`, so the agent's first query is not a cold build.
- **`mem_search` and `mem_context` rows now carry `authored_at`** (unix
  seconds), replacing the removed `needs_review` staleness signal. It is when
  the lesson was originally written (imported lessons predate `created_at`); the
  MCP instructions tell agents to verify old lessons about fast-moving code
  against current code.
- **`graph_symbol` `no_source` and `no_tests` options** (CLI: `--no-source`,
  `--no-tests`). `no_source` omits the queried symbol's own body; `no_tests`
  drops `_test.go` neighbors from the rows so the 50-row cap is spent on
  production code (`callers_in_tests` still reports how many exist, and
  `callers_total` stays comparable). Across 60 symbols of this repo, `direction=up`
  + `no_source` + `no_tests` cut response bytes by 69% versus the default; both
  options are opt-in and the default response is unchanged.
- **`graph_symbol` hint when most callers are interface-dispatch candidates.**
  When more than half of the callers arrive only via interface dispatch, the hint
  now says they are CHA over-approximations to verify with grep, instead of
  leaving the agent to infer it from `callers_via_interface`.
- **Depth selector on the graph viewer's Symbol page.** Pick depth 1–5, as in
  Flow; the page still opens at depth 1, where true caller and callee totals
  exist. Deeper views tag each row with its hop (`d2`) and count the rows shown ("50 shown")
  rather than presenting the capped list as a total.

### Changed
- **Default `search` and `mem_search` rows are compact.** Each row carries
  `id`, `kind`, `title`, `task_type`, `authored_at` and a `learned_preview` of
  up to 500 characters (suffixed `... (N chars total)` only when truncated);
  `score`, `overlap_score`, the other timestamps and the full `learned` body are
  no longer in list output. `get --id` / `mem_get` is the way to the full body.
- **An empty search says why and what to try.** A scoped search with no match
  suggests widening the scope (`--all-projects` on the CLI, `all_projects=true`
  over MCP); a global one suggests different keywords. A punctuation-only query
  returns a definitive empty result without touching the database. Both exit 0,
  and `total == 0` remains the machine check.
- **MCP server instructions cut from 4,252 to 1,757 chars (about 1,080 to 480
  tokens), and one text for every transport.** Claude Code shows the model only
  the first 2,048 chars of an MCP server's instructions, so on every Claude Code
  surface the graph guidance, the end-of-run `session_summary` rule, the
  blast-radius check and the no-secrets rule never reached the model. A quiz
  against the served text scored 3/8 on Claude Code before and 8/8 after
  (OpenCode 8/8 both). The numbered core loop (search, graph before edits, save,
  end-of-run summary) now fits in the first 512 chars, which Codex relies on
  standing alone. The instructions carry only when and why to call each tool;
  parameter and output detail (`learned_preview`, `all_projects`, `session_id`
  reuse, graph freshness/carried semantics) stays in the tool descriptions, and
  the narrate-what-you-learned line applies to droids-mem calls only. The
  HTTP/stdio fork on the summary sentence is gone: hooked hosts are told staging
  counts, and dedupe absorbs a redundant save. `TestInstructions_Budget` holds
  both limits.
- **`mem_corpus` `recent_sessions` includes manually saved summaries**, tagged
  with their origin, not only hook-staged ones.
- **Dependencies:** `mark3labs/mcp-go` 1.1.0, `modernc.org/sqlite` 1.59.0.

### Fixed
- **`save` validation errors report the real `retryable` value.** `save`
  answered `retryable: false` for every validation error, although a missing
  `--title`, `--what`, `--learned` or `--task-type` and a rejected tag are all
  fixable by the caller and retryable. `search`, `get` and `list` now pass the
  store's own `code` and `suggestion` through as well instead of a generic one.
- **`save --force --dry-run` previews the overwrite.** The dry run dropped
  `--force` and predicted a duplicate skip for a save that would have
  overwritten.
- **`graph_symbol` rejects an invalid `direction`** with a validation error
  instead of returning an empty success.
- **`save`, `search`, `context` and `get` reject stray positional arguments**
  with a usage error instead of silently ignoring them.
- **Graph viewer map no longer breaks on packages named `constructor`,
  `toString` or `__proto__`.** Package names come from the indexed repo and
  resolved to `Object.prototype` members through the map view's `{}` dicts,
  so rendering threw. The dicts are null-prototype now.
- **`graph ui` no longer prints the viewer URL once the browser opens.** The
  URL carries a 12-hour key, and printing it always put a replayable credential
  in logs and agent transcripts. `url` is now printed only when the browser
  could not be opened, or with `--no-open`. The opener's argv still carries the URL.
- **`ensure-server` now replaces the daemon when called from a local build.**
  Every build from source reports version `dev`, so a rebuilt binary kept
  talking to the previous build's daemon and `graph ui` served stale API and
  viewer code. A `dev` caller now always restarts the daemon (one restart per
  call, local builds only); release builds still compare versions. The `ui`
  field is gone from `/identity`.
- **Graph viewer symbol flow walks up to depth 5**, the same bound as
  `graph_symbol`; it was capped at 3. The build-error banner passed through the
  viewer URL is gone: a failed build opens the last good graph marked stale,
  and `graph ui` prints the error as `index_error`.
- **Mapper tier now indexes TypeScript type aliases and Python module-level
  bindings.** `type X = ...` in `.ts`/`.tsx` and every top-level assignment in
  `.py` were missing from `graph_symbol` and `graph_package`, so querying
  `ButtonProps` or `DEFAULT_WEIGHTS` returned `not_found` and a package's
  exported surface understated itself. Python has no constant syntax for the
  grammar to match, so every module-level binding is indexed rather than only
  `UPPER_CASE` names — gating on casing would hide public API such as `os.sep`.
  Dunder metadata like `__all__` stays out of package listings through the
  existing leading-underscore export rule. Closes #134.
- **A Python name defined twice in one scope is now one symbol, not several
  rows that `graph_symbol` could never resolve.** A `@property` getter and
  setter, `@overload` stubs, or a rebound module name shared one qname, so the
  lookup answered "ambiguous" and re-querying the exact qname returned the same
  ambiguity. The definitions now share one row whose source shows every body;
  calls from any of them still attribute to it. TypeScript is untouched: there a
  repeated qname means two different functions whose container was lost.
  Cached graphs rebuild once (indexer generation 10).

### Removed
- **The unused `pinned` and `review_after` columns and the `needs_review`
  flag** (schema v10). Nothing ever wrote them, so `pinned` was always false
  and `needs_review` never fired. They no longer appear in `mem_search`,
  `mem_context`, or `list` JSON; use `authored_at`/`created_at` for age.

## [1.3.0-beta.1] — 2026-09-14

Headline: a multi-language code graph with Next.js and JSX awareness, safer
self-updates and daemon replacement, and provenance-preserving shared memory.

### Added
- **Checksum-verifying install script** for macOS and Linux on `amd64` and
  `arm64`. The published install path now downloads a release binary, verifies
  its SHA-256 sidecar, smoke-tests it, and installs it to `/usr/local/bin` or
  `~/.local/bin`; `go install ...@latest` is no longer advertised because it
  cannot produce the release build with the required grammar subset.
- **Self-update support.** `droids-mem upgrade` downloads the matching release,
  verifies it, and atomically replaces a non-Homebrew binary. Metadata and
  checksum requests have deadlines, asset downloads have a 64 MB cap, and
  Homebrew installs are redirected to `brew upgrade droids-mem`. The TUI checks
  for stable updates on startup, caches the result for 24 hours, and shows the
  available version and upgrade command.
- **Python, TypeScript, TSX, and JavaScript code graphs.** A tree-sitter mapper
  tier now supplies symbols, imports, call edges, and package surfaces beside
  the resolved Go graph, without joining edges across tiers. Mapper answers are
  marked `precision: syntactic`; their resolution ladder narrows by receiver,
  enclosing class, imported binding, file, and package while retaining an
  explicitly capped repo-wide fallback.
  - `graph_symbol` accepts bare names, full qnames, and receiver-qualified forms
    such as `UserPersonaModel.dominant_persona`.
  - `graph_package` accepts dotted, slash, bare, leaf, and directory forms and
    aggregates descendant modules for JavaScript, TypeScript, and Python.
  - Rendered source fences now match the source language instead of labelling
    every body as Go.
- **JSX component call edges.** Opening and self-closing component tags,
  including member expressions, now contribute callers, call paths, and
  `transitive_callers`; lowercase HTML and namespaced tags remain excluded.
- **Next.js App Router navigation results.** Proven `next/link` and
  `next/navigation` sites resolve bounded literal, constant, concatenated,
  template, and finite-conditional destinations against the route inventory.
  Resolved and unresolved destinations are reported separately from call edges,
  so caller and blast-radius semantics remain unchanged.
- **Shared-memory authoring provenance.** `authored_at` records when a lesson
  was originally written while `created_at` remains the local import time.
  Imports preserve peer origin, clamp future timestamps, exports coarsen the
  value to a UTC day, and force corrections keep the existing origin. The
  transactional `v8→v9` migration backfills legacy and archived rows from
  `created_at`, while shared summaries are fenced from personal retention.

### Changed
- **Mapper builds now read and parse each file once.** The mapper's performance
  work was measured in two separate stages on a 200-file fixture: parser pooling
  and tree release reduced build time from 4.616 s to 290 ms and allocation from
  4.782 GiB to 210.6 MiB; the later single-parse scan independently reduced
  295 ms to 142 ms (`-51.88%`) while adding JSX extraction.
- **Code-graph answers expose their trust boundary.** `callers_in_tests`,
  `callers_via_interface`, `carried`, `stale_units`, `tests_skipped`, and true
  truncated totals distinguish type-checked, syntactic, partial, and capped
  answers. `freshness.stale` is reserved for whole-graph fallback after a real
  build failure; a single broken Go package degrades only its outgoing edges.
- **Go test callers are indexed.** Package variants are deduplicated, test-file
  edits invalidate the graph, and production callers sort ahead of tests at the
  neighbour cap. `graph_package` keeps test declarations out of the public
  surface, reports `tests_count`, and leaves them queryable by name.
- **README rewritten around the current user path:** installation, agent
  connection, the eight MCP tools, graph precision, data safety, and operations.

### Fixed
- **Released binaries now detect upgrades correctly.** Version comparison
  accepts the workflow-injected `v` prefix instead of constructing invalid
  `vv...` semver values, so both `droids-mem upgrade` and the TUI banner can see
  a newer stable release.
- **Graph caches and rebuilds stay coherent.** Cache stamps include graph schema
  and indexed-extension changes; non-Go repositories anchor to the nearest
  `.git`; build-output directories are excluded; unreadable single-symbol
  mapper files carry forward correctly; and inherited `tsconfig` aliases resolve
  relative to the config that defined them. Alias configs use bounded,
  regular-file reads and still participate in invalidation when rejected.
- **Graph failure guidance is consistent.** `graph index`, `graph symbol`, and
  `graph package` report build/type-check failures as `retryable:false`, because
  rerunning unchanged source cannot succeed.
- **`prune --suggest-dupes` uses the save path's tokenizer.** Punctuation now
  splits identifiers consistently with FTS5 instead of collapsing terms such as
  `store.Save` into an unmatchable token.
- **The phone scrub detector follows the E.164 minimum.** Its seven-digit floor
  no longer irreversibly redacts common signed deltas such as `+370 bytes` and
  `+46%`; longer numeric deltas remain a documented residual.

### Security
- **Daemon shutdown and replacement require PID-bound proof.** `/identity`
  returns the serving version, PID, and an HMAC `pid_proof` bound to that PID.
  `uninstall --all` and `ensure-server` signal only when the listener proves it
  is the pidfile process; otherwise they return `not_verified`, preserve the
  pidfile, and leave the process running. A proven superseded daemon is replaced
  before the old process finishes draining; clients with a live MCP stream must
  reconnect.

## [1.2.1] — 2026-08-10

Headline: the MCP bridge stops trusting predictable secrets and loopback HTTP —
the bearer token now comes from crypto/rand and Claude Code connects over stdio
— plus a code-graph reliability pass, a retrieval-ranking pass, and a
fail-loud migration ladder.

### Security
- **MCP bearer token minted from crypto/rand** (issue #98). The token was
  `tok_` + oklog/ulid, whose default entropy is math/rand seeded with
  process-start nanotime — recoverable from the token file's own mtime by seed
  search, and the only barrier between another local account and the whole
  corpus. Now 32 bytes of crypto/rand, base64 RawURL (256 bits). Existing
  installs keep the old token until `~/.droids-mem/token` is deleted with the
  fixed binary on PATH.
- **Claude Code connects over stdio instead of loopback HTTP** (issue #98):
  `install --all` registers the server with `claude mcp add` using the stdio
  transport (`droids-mem serve --stdio`) — no port, no token file; the host
  owns the lifecycle, and the session-memory hooks stay in
  `~/.claude/settings.json`.
- **Code-graph cache hardened** (issue #98): the per-repo build lock can be
  abandoned when the waiting caller's context expires; a completed build lands
  on a 0600 temp file renamed into place (never world-readable); orphaned
  cache dirs (deleted worktrees, temp dirs) are swept best-effort, keeping any
  directory it cannot prove orphaned.

### Added
- **Code-graph status line**: `droids-mem statusline` prints
  `droids-mem:<tool>` when `graph_last` is under 60 s old, nothing otherwise —
  a Claude Code statusLine segment that makes code-graph use visible instead
  of silent. Both the MCP handlers and the `graph` CLI stamp it.
- **Migration ladder golden fixtures** (issue #97): per-version schema
  snapshots `schema_v0..v7.sql` under `internal/db/testdata/`, regenerated
  idempotently by `gen_fixtures.sh`; the parity test byte-compares migrated
  DBs against fresh ones (excluding FTS shadow tables) and asserts the porter
  tokenizer from the stored CREATE VIRTUAL TABLE text.

### Changed
- **Migration ladder restructured** (issue #97): rung 7→8 flips the FTS
  tokenizer from trigram to porter with a row-preserving reindex inside the
  rung transaction; rung 0→1 fixes the v0→v1 `scope` default to match the
  fresh schema (`personal`). `store.Migrate` shrinks to precondition + optional
  rescrub + sentinel. **`migrate --rescrub` now fails loudly (exit 5)** when
  two rows converge to the same fingerprint — a `FingerprintCollisionError`
  names both rows instead of silently dropping one.
- **TUI: code-graph tab removed** (`ctrl+g`). The graph browser duplicated the
  `graph` CLI and the `graph_symbol` / `graph_package` MCP tools, and it was
  the only reason the TUI depended on `internal/graph`. Graph use now surfaces
  through the status line instead.
- **`mem_search` ranks by the project's bm25 column weights** (issue #82):
  retrieval now uses the same column weights as dedupe (`title` 3 / `learned`
  2 / `what` 1 / `tags` 1) instead of flat ranking; the no-query browse tier
  ranks by recency instead of `task_type` MATCH (issues #76/#79); overlap
  weights and the recall floor were retuned against the benchmark (issue #81).
- **Newest-N ordering tiebroken on `id DESC`** (issues #58/#85): rows sharing
  a timestamp no longer order arbitrarily.
- **CI hardened** (issue #87): every third-party action pinned to a full
  40-char commit SHA, dependency-review job added, top-level read-only
  permissions with per-job grants, and release-gated workflows that validate
  the tag (`vMAJOR.MINOR.PATCH`, tag must be an ancestor of main, and
  CHANGELOG.md must carry the version section). Also adds SECURITY.md, a
  dependabot config, and a PR template.

### Fixed
- **Code-graph async rebuild lifecycle** (issue #73). Six defects on the
  warm-serve path, found by exercising it end to end:
  - A completing rebuild closed the SQLite handle its caller was still
    querying, so a build landing mid-response surfaced as
    `sql: database is closed` instead of the intended degraded stale answer.
    Handles are refcounted now and close only when the last holder releases.
  - A superseded build's completion channel was never closed, so
    `graph_build_wait` waited out its full timeout for a build whose result had
    already been discarded.
  - `graph_build_wait` ignored its `timeout` when no rebuild was in flight: it
    started one and immediately reported `completed: true`, and on a
    never-indexed repo it ran a full synchronous build regardless of the
    timeout. The timeout now bounds every path, expiry reports
    `completed: false` rather than an error, and waiting attaches to the build
    it triggered.
  - A repo that stopped type-checking relaunched a full `go/packages` load on
    *every* query. The retry is now suppressed while the source still hashes to
    a stamp that already failed; any edit lifts it. This covers the first-ever
    index too: a repo that has never been indexed *and* does not type-check
    reports the recorded reason instead of rebuilding on every query, whether or
    not the caller that triggered the failing build stayed to see it.
  - The per-repo build lock ignored the waiting caller's context. Since an
    abandoned cold build keeps that lock until it lands, a second caller blocked
    for the whole build no matter what deadline it asked for — `graph_build_wait`
    included. Acquiring the lock can now be abandoned when the caller's context
    expires; taking an uncontended lock still never fails.
  - The `graph_build_wait` timeout response reported an empty stamp, hiding the
    valid stamp of the graph still being served.
  - A first-ever index ran on the caller's context, so a client disconnecting
    mid-build discarded all the work and the next query restarted from zero.
    The build now survives an abandoned caller while the caller's own wait stays
    bounded.
- **CLI and PATH-less servers can refresh a stale graph** (issue #95): the
  `graph` CLI and a server started with no `go` on PATH can now refresh a
  stale index through the Go toolchain resolver.
- **Ghost callers dropped** (issues #69/#88): a call made *from* inside a
  closure is attributed to the enclosing declaration; a call *into* a closure
  is no longer reported as a caller of the function it was passed to.

## [1.2.0] — 2026-07-22

### Changed
- **README rewritten** as a landing page — problem-first structure, no ASCII
  art, concise sections for quick scan, clearer positioning for new users.
  Adds a "For whom?" section, a "Contributing" call-to-action, and a compact
  CLI reference table.

### Added
- **Opt-in shared context** (ADR-0028 / ADR-0029): memories carry a
  `scope` (`personal` | `shared`); `scope` now defaults to `personal` (v4→v5
  migration backfills every existing row) so nothing leaves the local store
  implicitly. Sharing is driven from the **TUI**: `s` cycles a scope filter,
  `^s` opens a confirm dialog that flips the selection into a **git-tracked
  shared pool** (`shared.jsonl`) and pushes, `^p` pulls a teammate's pool, `^x`
  unshares a row back to personal. Every shared copy is scrubbed at the trust
  boundary; import dedupes across sources by fingerprint + Jaccard. Store
  primitives (`ExportShared` / `ImportShared` / `CountShared` / `SetScope`) back
  it; no CLI `share`/`export`/`import` verbs.
- **Uninstall command** (issue #27): `droids-mem uninstall` mirrors `install` —
  removes the session-memory hooks from `~/.claude/settings.json`, deregisters
  the MCP bridge, and strips the CLAUDE.md guidance block. Idempotent and
  non-destructive to unrelated config; `--project`, `--host codex|opencode`,
  and `--print` mirror `install`.
- **TOON on the code-graph surface** (ADR-0027): `graph_symbol` / `graph_package`
  (MCP + CLI) render their signatures-first neighbor arrays as TOON
  (Token-Oriented Object Notation) — one shared header per array plus bare
  rows, dropping the per-row JSON key repetition on the tabular graph output.
- **`implements` edges on `graph_symbol`** (issue #48): an exact-match symbol
  surfaces its interface↔concrete `implements` relationships alongside
  callers/callees.
- **Threshold-tuning log** (ADR-0026): an env-gated append log that records the
  two unvalidated retrieval thresholds' live score distributions
  (`jaccardDupeThreshold` near-dupe gate, `DefaultRelevanceFloor` recall floor)
  so they can be retuned from data instead of inspection. Off by default.
- **Multi-host install** (ADR-0019): `droids-mem install --host codex|opencode`
  registers droids-mem as a stdio MCP server in that host's config
  (`~/.codex/config.toml` / `~/.config/opencode/opencode.json`). Idempotent and
  non-destructive; `--print` shows the snippet without writing. `--all` stays
  Claude-only.
- **Stdio transport**: `droids-mem serve --stdio` serves MCP over stdin/stdout
  for hosts that spawn the server as a child process — no port, token, or
  `ensure-server`; the host owns the lifecycle. `--addr`/`--endpoint` are
  ignored. On stdio hosts the server instructions tell the model to save its
  own end-of-run `session_summary` (no summary hook is wired); dedupe keeps
  that safe if a hook is added later.
- **Recall benchmark** (ADR-0025): a fixed 24-memory / 33-paraphrase corpus in
  `internal/store/recall_benchmark_test.go` that scores retrieval across the
  vocabulary gap and fails the build on regression; report in
  [`eval/RESULTS.md`](eval/RESULTS.md), summary in the README.

### Changed
- **Graph neighbor truncation ranks by same-package first** (issue #49): when a
  hub symbol's callers/callees exceed the cap, the kept set favours
  same-package neighbors, and the response reports honest totals so a
  truncated list is visible as truncated.
- **`graph_symbol` per-tool adoption counter** (issue #51): a byte-append
  side-file (0600) tallies how often each graph tool is invoked, for adoption
  telemetry without touching `mem.db`.
- **`transitive_callers` omitted on non-callable symbols** (issue #47): the
  blast-size field only appears where a call graph exists, not on types/vars.
- **Boot gate auto-remediates** (issue #29): a stale scrub baseline now
  auto-runs `migrate --rescrub` on the first non-bypassed command instead of
  taking down all memory tools until a manual migrate. The `boot_gate` error
  only surfaces if the auto-migration itself fails.
- **MCP runtime errors return a structured envelope** (`status`, `error`,
  `message`, `retryable`, `suggestion`) — the dominant case is a transient
  `BEGIN IMMEDIATE` write-lock timeout under concurrent writers, so the agent
  sees `retryable` instead of a raw `SQLITE_BUSY` string.

## [1.1.1] — 2026-07-04

Headline: a native code graph so agents answer "what calls X" from a
pre-built index instead of grep, plus a retrieval and TUI pass.

### Added
- **Native code graph** (ADR-0020): a per-repo Go symbol + call-edge index
  (`go/packages` + `callgraph/cha`, interface dispatch resolved,
  over-approximate) under `~/.droids-mem/graphs/<hash>/`. Auto-rebuilds on repo
  change; a repo that stops type-checking serves the last good graph flagged
  `stale`. Shares nothing with the memory model — no scrub, no dedupe, never
  `mem.db`.
- `droids-mem graph` CLI: `index` (build/refresh), `symbol <name>` (source +
  callers/callees as signature stubs), `package <path>` (exported surface).
- **Two new MCP tools** — `graph_symbol`, `graph_package` — bringing the tool
  surface to six. Signatures-first: neighbors come back as one-line stubs,
  full body only for the exact qname asked.
- `graph_symbol` reports `transitive_callers` (blast size) on an exact match so
  a change's risk is visible before walking it; `direction=up depth>1` lists
  the blast radius, `to` gives the call path between two symbols. Bounded at
  500 (`blastCap`).
- `graph_symbol` search fallback: an unresolved `symbol` is treated as a task
  phrase and returns a relevance-ranked `matches` menu of signatures.
- **Write-time supersession** (ADR-0018): `supersedes=<id>` on save
  hard-deletes the target row in the same transaction.
- MCP server instructions for cross-host proactive integration (ADR-0019),
  plus agent-first friction fixes.

### Changed
- **FTS5 tokenizer wrapped with the porter stemmer** — folds morphological
  variants (`cancel` / `cancels` / `cancelling`) for better recall. Does not
  bridge true synonyms.
- **TUI redesigned** (phases 1 + 2 + refactor): a **CONNECTIONS** view showing
  how memories link to each other and to their source files. The stub Graph
  tab was dropped.
- Context bundle gained **modes** — `orient` (default, snippets) and `deep`
  (full bodies).
- Graph rebuilds skip test-file-only changes.

### Fixed
- MCP session-hook infinite-block loop and hook overuse (count-based staleness
  + `stop_hook_active` guard).

### Removed
- `internal/toon` (unused).

## [1.1.0] — 2026-06-18

Session memory: droids-mem now records a summary at the end of every Claude
Code session and replays relevant prior memories when related work starts —
via native hooks, no shell scripts or `jq`.

### Added
- **Native Claude Code session auto-summary** (ADR-0016). `droids-mem session
  hook` reads each hook's JSON on stdin and dispatches: `PostToolUse` (intake
  gate), `Stop` (record progress once enough work is unstaged), `SessionEnd`
  (flush staged summary), `SessionStart` (start bridge, recover crashed runs),
  `UserPromptSubmit` (inject relevant memories). Every hook fails open.
- `droids-mem install` wires the hooks into `~/.claude/settings.json`
  (`--project` targets `./.claude`, `--print` previews); `install --all` also
  starts the bridge, runs `claude mcp add`, and appends a CLAUDE.md block.
- `droids-mem tui`: interactive three-pane terminal browser (KINDS sidebar,
  list, detail) with live-search.
- `droids-mem recent-sessions`: list recent auto-saved session summaries.
- `droids-mem prune` (ADR-0010): manual delete by id + `--suggest-dupes`
  duplicate-cluster discovery. Retention is never automatic.
- Context bundle expand signal.

### Changed
- Module path lowercased to `github.com/samuelmolero26/droids-mem` for
  `go install` compatibility.

## [1.0.1] — 2026-06-09

### Fixed
- Corrected the module path so `go install` resolves the repository.

### Removed
- `CONTEXT.md` and `M0-decisions.md` from the repository.

## [1.0.0] — 2026-06-09

First public release. v1.0 ships the PII scrub pipeline, the `scope` column,
and a `PRAGMA user_version` migration mechanic on top of the existing
single-DB MCP server. Workspaces (ADR-0005) and git-JSONL sync (ADR-0006)
are deferred to v1.1 / v1.2.

### Added
- **PII scrub pipeline** (ADR-0007): 13 patterns redacted on save, single-pass
  merge with longer-wins / earlier-declaration tie-break. Pattern order:
  `pem_key` → `jwt` → `aws_key` → `github_token` → `stripe_key` → `slack_token`
  → `anthropic_key` → `openai_key` → `ssn` → `credit_card` (Luhn) → `phone`
  (E.164) → `private_ipv4` → `email`. Bracketed per-category redaction tokens
  (`[EMAIL]`, `[AWS_KEY]`, …).
- `scope TEXT DEFAULT 'shared' CHECK(scope IN ('personal','shared'))` column on
  `memories`. Optional on `mem_save`; forward-compat for the v1.1 workspace
  model.
- `scrub_pattern_version INTEGER DEFAULT 1` + nullable `scrub_counts TEXT` JSON
  column on `memories` for per-row scrub provenance.
- `meta(key, value)` table. `scrub_baseline_complete=1` sentinel gates the
  binary against pre-v1.0 plaintext databases.
- `droids-mem migrate --rescrub`: walks every row through the new scrub
  pipeline atomically, rewrites text fields, sets the sentinel.
- `droids-mem migrate --no-rescrub`: sets the sentinel without rewriting rows
  (escape hatch for already-trusted DBs).
- `droids-mem scrub --check <file>`: runs the pipeline against arbitrary text,
  prints the `ScrubReport`, no DB writes. `--test` runs the fixture corpus.
- `droids-mem doctor --scrub-stats`: aggregates `memories.scrub_counts` plus
  process-lifetime counters for `scrub_emptied_learned` and
  `tag_contains_secret` rejections.
- Field caps on save: `title=200`, `what=8192`, `learned=4096`, `tags=500`.
  Exceeding any cap returns `field_too_large`.
- Skip responses include `matched_title` + `matched_learned` so callers see
  exactly which row dedupe collided with.
- `scrub` block on save responses whenever `redaction_count > 0`
  (saved / skipped / updated, plus `scrub_emptied_learned` errors).
- `--version` flag on the root command.

### Changed
- **FTS5 tokenizer flipped** from `trigram` to `unicode61 tokenchars '_-'`.
  snake_case + kebab-case identifiers now index atomically.
  ~2-2.5× storage reduction on `memories_fts`. Migration drops + recreates the
  virtual table inside the `migrate --rescrub` transaction.
- Save-path normalization aligned with the new tokenizer: punctuation regex
  changes from `[^\w\s]` to `[^\w\s\-]` in `searchTerms`, `tokenSet`, and
  `normalizeForFP`. **Side effect**: fingerprints for existing rows change.
  `migrate --rescrub` re-fingerprints every row in the same transaction.
- `searchTerms` capped at 100 terms, sorted length-desc, to keep BM25 query
  construction bounded under caps-saturated 8 KB `what` fields.
- `fetchAllUserRulesConn` capped at 5 rows (older `user_rule` entries remain
  queryable via `mem_search kind=user_rule`).
- PRD §3.2 retuned to per-tier bundle targets: always tier = 1 last_session +
  ≤5 user_rules (full body); browse tier = ≤10 error_resolution + ≤10
  task_pattern (snippet). Replaces the old "≤10 items total" target.

### Fixed
- `mem_save --dry-run` no longer writes to the database. The full validate →
  scrub → dedupe → persist pipeline now runs inside a transaction that is
  always rolled back on dry runs.
- `mem_save` stopped echoing raw input back into the response payload on
  validation failure (sensitive content surfaced via error envelope only).
- Removed dead `DROP INDEX IF EXISTS idx_memories_task_kind` from the fresh
  DDL — was a no-op on every cold start since the composite index replaced it.

### Security
- MCP server binds to `127.0.0.1` by default; non-loopback binds emit a
  plaintext warning to stderr.
- `/identity?nonce=<n>` proves listener ownership of the bearer token via
  `HMAC-SHA256(token, nonce)`. `ensure-server` uses it to defend against port
  squatting.
- Tags strict-reject on scrub match: any tag containing a redacted pattern
  causes the save to fail with `tag_contains_secret` (`retryable:true`). No
  silent auto-strip.

### Migration notes
v1.0 refuses to boot against a pre-scrub database. Run either:

```
droids-mem migrate --rescrub      # rewrite every row through the scrub pipeline
droids-mem migrate --no-rescrub   # acknowledge plaintext, set the sentinel only
```

Both forms are atomic per DB. After either completes, the v1.0 binary boots
normally.

### Deferred
- **ADR-0005** (three-layer workspace model) → v1.1.
- **ADR-0006** (git-JSONL sync) → v1.2.
- `workspace.yml` / inline scrub config → v1.1. v1.0 pattern set + order are
  hardcoded.

[Unreleased]: https://github.com/SamuelMolero26/droids-mem/compare/v1.3.0...HEAD
[1.3.0]: https://github.com/SamuelMolero26/droids-mem/compare/v1.3.0-beta.1...v1.3.0
[1.3.0-beta.1]: https://github.com/SamuelMolero26/droids-mem/compare/v1.2.1...v1.3.0-beta.1
[1.2.1]: https://github.com/SamuelMolero26/droids-mem/compare/v1.2.0...v1.2.1
[1.2.0]: https://github.com/SamuelMolero26/droids-mem/compare/v1.1.1...v1.2.0
[1.1.1]: https://github.com/SamuelMolero26/droids-mem/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/SamuelMolero26/droids-mem/compare/v1.0.1...v1.1.0
[1.0.1]: https://github.com/SamuelMolero26/droids-mem/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/SamuelMolero26/droids-mem/releases/tag/v1.0.0
