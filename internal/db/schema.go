package db

// ddl defines all tables, indexes, and triggers for a fresh v1.0 DB.
// Executed once at DB init for new databases. All statements are idempotent
// (IF NOT EXISTS). Existing databases are upgraded via the migration ladder
// in migrations.go — do NOT add ALTER TABLE here.
//
// memories uses INTEGER rowid implicitly (TEXT PRIMARY KEY id is separate).
// FTS5 external-content sync (memories_fts) keys on this rowid. Do NOT use
// INSERT OR REPLACE or REPLACE INTO on memories — those reassign rowid and
// silently desync the FTS index. Use ON CONFLICT DO UPDATE for upserts.
//
// authored_at is when the lesson was WRITTEN; created_at is when it entered
// THIS store. They are equal for a locally-authored row and diverge on
// import, where ImportShared re-stamps created_at to the local import time
// but carries the peer's authored_at forward. Pure provenance: it is never an
// ORDER BY key — an old peer lesson must not jump the newest-first queue.
//
// Column comments live HERE, not inside the CREATE TABLE body: SQLite stores
// the statement text verbatim in sqlite_master, but a column added later by
// ALTER TABLE carries no comment. An inline comment therefore makes a fresh
// DB permanently unequal to a migrated one and breaks
// TestInit_FreshMatchesMigratedShape.
const ddl = ddlTables + FTSSchema + ddlMeta

const ddlTables = `
CREATE TABLE IF NOT EXISTS memories (
    id                    TEXT    PRIMARY KEY,
    session_id            TEXT    NOT NULL,
    task_type             TEXT    NOT NULL,
    kind                  TEXT    NOT NULL CHECK(kind IN ('error_resolution','task_pattern','user_rule','session_summary')),
    title                 TEXT    NOT NULL,
    what                  TEXT    NOT NULL,
    learned               TEXT    NOT NULL,
    tags                  TEXT    NOT NULL DEFAULT '',
    fingerprint           TEXT    NOT NULL,
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL,
    scope                 TEXT    NOT NULL DEFAULT 'personal' CHECK(scope IN ('personal','shared')),
    scrub_pattern_version INTEGER NOT NULL DEFAULT 1,
    scrub_counts          TEXT,
    expand_count          INTEGER NOT NULL DEFAULT 0,
    last_expanded_at      INTEGER,
    origin                TEXT    NOT NULL DEFAULT 'manual' CHECK(origin IN ('manual','auto')),
    authored_at           INTEGER NOT NULL DEFAULT 0,
    CHECK(updated_at >= created_at)
);

-- archived_memories is the soft-delete destination for supersede (ADR-0030):
-- an explicit 1:1 column mirror of memories plus archived_at. No FTS, no
-- triggers -- archived rows are deliberately invisible to mem_context/
-- mem_search/review list. The explicit column list (not SELECT-star at
-- archive time) is checked against memories via a PRAGMA table_info parity
-- test so future ALTERs on memories fail loud here instead of silently
-- dropping a column from the archive copy.
--
-- authored_at sits LAST here, after archived_at, because rung 8→9 adds it via
-- ALTER TABLE and ALTER can only append. Fresh has to match the order a
-- migrated DB ends up with, not the mirror order of memories.
CREATE TABLE IF NOT EXISTS archived_memories (
    id                    TEXT    PRIMARY KEY,
    session_id            TEXT    NOT NULL,
    task_type             TEXT    NOT NULL,
    kind                  TEXT    NOT NULL,
    title                 TEXT    NOT NULL,
    what                  TEXT    NOT NULL,
    learned               TEXT    NOT NULL,
    tags                  TEXT    NOT NULL DEFAULT '',
    fingerprint           TEXT    NOT NULL,
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL,
    scope                 TEXT    NOT NULL DEFAULT 'personal',
    scrub_pattern_version INTEGER NOT NULL DEFAULT 1,
    scrub_counts          TEXT,
    expand_count          INTEGER NOT NULL DEFAULT 0,
    last_expanded_at      INTEGER,
    origin                TEXT    NOT NULL DEFAULT 'manual',
    archived_at           INTEGER NOT NULL,
    authored_at           INTEGER NOT NULL DEFAULT 0
);

-- meta holds singleton key/value markers (e.g. scrub_baseline_complete).
-- Used by the boot gate to refuse startup against pre-scrub databases that
-- have not yet been rescrubbed or explicitly acknowledged. Fresh v1.0 DBs
-- set scrub_baseline_complete=1 at init since there are no pre-scrub rows.
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_memories_fingerprint ON memories(fingerprint, task_type, kind);
-- idx_memories_kind stands alone because kind is the SECOND column of the
-- composite below, so no leftmost prefix covers a kind-only lookup. There is
-- deliberately no idx_memories_task_type: task_type IS the composite's leftmost
-- column, so the composite already serves every task_type-only lookup on the
-- same access path. Verified on EXPLAIN QUERY PLAN — with the standalone index
-- dropped, "WHERE task_type=?" plans as
-- "SEARCH USING INDEX idx_memories_task_kind_created (task_type=?)" and
-- "GROUP BY task_type" still takes a covering scan of the composite.
CREATE INDEX IF NOT EXISTS idx_memories_kind              ON memories(kind);
-- idx_memories_task_kind_created composite covers leftmost-prefix (task_type)
-- and (task_type, kind) lookups AND eliminates the ORDER BY sort step for the
-- session_summary prune (save.go), fetchLastSession, fetchAllUserRules.
-- (Prior idx_memories_task_kind dropped in earlier migration — DROP line
-- removed v1.0 per perf-engineer rec #5.)
--
-- The trailing "id DESC" is load-bearing, not cosmetic. Those queries order by
-- "created_at DESC, id DESC" (ADR-0033); without id in the index SQLite adds
-- "USE TEMP B-TREE FOR LAST TERM OF ORDER BY", which sorts each same-second
-- tie group. That costs nothing when rows have distinct seconds, but it makes
-- LIMIT stop being an early exit inside a tie group — and a bulk ImportShared
-- re-stamps every row to the same second, so the retention prune degrades from
-- O(1) to O(tie-group). Measured 13µs flat vs 720µs at a 2000-row tie group.
CREATE INDEX IF NOT EXISTS idx_memories_task_kind_created ON memories(task_type, kind, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_memories_created_at        ON memories(created_at DESC, id DESC);
-- idx_memories_origin_created serves the auto-summary recency read
-- (recent-sessions: WHERE origin='auto' ORDER BY created_at DESC LIMIT N) and
-- the origin-keyed eviction scan (ADR-0016). Never joined on FTS.
CREATE INDEX IF NOT EXISTS idx_memories_origin_created    ON memories(origin, created_at DESC, id DESC);

-- memory_files is the file-provenance relation (ADR-0021 Phase 2): the files a
-- Claude Code session read or changed, keyed by the droids-mem session_id the
-- session's memories carry. Orthogonal to the Memory model — never joined to
-- memories_fts, never scrubbed, deduped, or retained; it feeds the future Graph
-- tab's file→graph-node join. Composite PK dedupes repeat touches of a file.
CREATE TABLE IF NOT EXISTS memory_files (
    session_id TEXT    NOT NULL,
    file_path  TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, file_path)
);

-- Pairs a save surfaced for the agent to judge. An edit or delete of either
-- side drops the pair, so no verdict outlives the text it judged.
CREATE TABLE IF NOT EXISTS memory_pairs (
    new_id     TEXT    NOT NULL,
    old_id     TEXT    NOT NULL,
    verdict    TEXT    NOT NULL DEFAULT 'pending'
        CHECK(verdict IN ('pending','compatible','conflicts','stale')),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (new_id, old_id)
);
CREATE INDEX IF NOT EXISTS idx_memory_pairs_old ON memory_pairs(old_id);
CREATE TRIGGER IF NOT EXISTS memory_pairs_ad
AFTER DELETE ON memories BEGIN
    DELETE FROM memory_pairs WHERE new_id = OLD.id OR old_id = OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS memory_pairs_au
AFTER UPDATE OF title, what, learned ON memories
WHEN OLD.title IS NOT NEW.title OR OLD.what IS NOT NEW.what OR OLD.learned IS NOT NEW.learned BEGIN
    UPDATE memory_pairs SET verdict = 'stale' WHERE new_id = OLD.id OR old_id = OLD.id;
END;
`

// FTSSchema is the FTS5 virtual table + the three sync triggers (AI/AD/AU)
// for a FRESH database. It is the current shape only — it is NOT shared with
// the migration ladder. Rung 7→8 carries its own frozen copy (ftsSchemaV8 in
// migrations.go) because a rung is history: a change here must never rewrite
// what an already-shipped user_version transition executes.
//
// So a tokenizer or column change here does NOT reach existing databases on
// its own. It needs a new ladder rung as well, or migrated DBs silently keep
// the old shape while fresh DBs get the new one — same user_version, no error.
// TestInit_FreshMatchesMigratedShape fails when that rung is missing.
//
// FTS5 tokenizer (decision #17, + porter ADR-0018-era retrieval pass): the
// porter stemmer wraps unicode61, folding morphological variants (cancel /
// cancellation, panic / panicked) to a common stem at both index and query
// time so paraphrased lessons match. unicode61's underscore + hyphen token
// chars are preserved underneath, keeping snake_case and kebab-case atomic.
// porter does NOT bridge true synonyms (panic <-> nil pointer) — that gap is
// left to write-time canonical tags, not retrieval-side machinery (embeddings
// rejected: local-first, pure-Go, no CGO).
// Existing databases pick up the stemmer via the boot ladder rung 7→8 on
// first open after an upgrade (once per DB, before the boot gate runs).
const FTSSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    title,
    what,
    learned,
    tags,
    content='memories',
    content_rowid='rowid',
    tokenize='porter unicode61 tokenchars ''_-'''
);

-- FTS sync: INSERT
CREATE TRIGGER IF NOT EXISTS memories_ai
AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, title, what, learned, tags)
    VALUES (NEW.rowid, NEW.title, NEW.what, NEW.learned, NEW.tags);
END;

-- FTS sync: DELETE
CREATE TRIGGER IF NOT EXISTS memories_ad
AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, title, what, learned, tags)
    VALUES ('delete', OLD.rowid, OLD.title, OLD.what, OLD.learned, OLD.tags);
END;

-- FTS sync: UPDATE (delete old entry, insert new). Scoped to the indexed text
-- columns (decision: scoped trigger, ADR-0013) so metadata-only updates — the
-- Expand signal increment in particular — do NOT trigger a full FTS
-- delete+reinsert. An UPDATE that touches none of title/what/learned/tags has
-- no business re-indexing FTS.
CREATE TRIGGER IF NOT EXISTS memories_au
AFTER UPDATE OF title, what, learned, tags ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, title, what, learned, tags)
    VALUES ('delete', OLD.rowid, OLD.title, OLD.what, OLD.learned, OLD.tags);
    INSERT INTO memories_fts(rowid, title, what, learned, tags)
    VALUES (NEW.rowid, NEW.title, NEW.what, NEW.learned, NEW.tags);
END;
`

const ddlMeta = `
-- Fresh DBs come up scrub-ready: there are no pre-scrub rows to rewrite, so
-- the boot gate sentinel is stamped immediately. Old databases reach this
-- key via 'droids-mem migrate --rescrub' (writes '1' after rewriting rows)
-- or '--no-rescrub' (writes '1' to acknowledge plaintext stays as-is).
INSERT INTO meta(key, value) VALUES('scrub_baseline_complete', '1')
    ON CONFLICT(key) DO NOTHING;
`
