package db

import (
	"database/sql"
	"fmt"
)

// CurrentSchemaVersion is the user_version that a fully-initialized
// database reports. Bump when adding a new entry to the migrations ladder.
const CurrentSchemaVersion = 16

// migration is one rung in the PRAGMA user_version ladder. Each rung runs
// inside its own transaction; partial failure rolls back atomically.
//
// Migrations MUST be appended in monotonically increasing (from, to) order.
// Rungs are not allowed to skip versions.
type migration struct {
	from int
	to   int
	sql  string
	fn   func(*sql.Tx) error // data rewrite SQL cannot express; optional
}

// migrations is the ordered ladder applied by Migrate. v0 = pre-v1.0 schema
// (no scope, scrub_pattern_version, scrub_counts, or meta). v1 = v1.0 schema
// matching schema.go ddl for a fresh DB.
//
// The FTS5 tokenizer flip (decision #17 in the v1.0 plan) lives in rung 7→8:
// the auto-applied ladder drops the trigram FTS + sync triggers, recreates
// them with the porter stemmer, and reindexes from memories — all inside the
// rung transaction. store.Migrate no longer owns any FTS work; it performs
// only the optional rescrub row rewrite and the scrub-baseline sentinel stamp.
//
// Every rung's SQL is frozen at the shape it shipped with and never composed
// from the live schema.go consts — see ftsSchemaV8 for why, and
// TestMigrations_RungsDoNotEmbedLiveSchema for the guard.
var migrations = []migration{
	{from: 0, to: 1, sql: migrationV0ToV1},
	{from: 1, to: 2, sql: migrationV1ToV2},
	{from: 2, to: 3, sql: migrationV2ToV3},
	{from: 3, to: 4, sql: migrationV3ToV4},
	{from: 4, to: 5, sql: migrationV4ToV5},
	{from: 5, to: 6, sql: migrationV5ToV6},
	{from: 6, to: 7, sql: migrationV6ToV7},
	{from: 7, to: 8, sql: migrationV7ToV8},
	{from: 8, to: 9, sql: migrationV8ToV9},
	{from: 9, to: 10, sql: migrationV9ToV10},
	{from: 10, to: 11, sql: migrationV10ToV11},
	{from: 11, to: 12, fn: rekeyFingerprints},
	{from: 12, to: 13, sql: migrationV12ToV13},
	{from: 13, to: 14, sql: migrationV13ToV14},
	{from: 14, to: 15, sql: migrationV14ToV15},
	{from: 15, to: 16, sql: migrationV15ToV16},
}

// migrationV0ToV1 widens the row shape and adds the meta table.
//
// The scope column DEFAULT is 'personal' — matching schema.go ddl — so a
// migrated v0 DB's stored CREATE text is byte-identical to fresh (SM-R6
// parity). The change is data-identical: save.go always writes scope
// explicitly, the v4→v5 backfill still runs (a no-op), and only newly-migrated
// v0 DBs see the text difference. Pre-existing migrated DBs keep their
// historical stored text (version gate), and that DEFAULT never fires.
const migrationV0ToV1 = `
ALTER TABLE memories ADD COLUMN scope TEXT NOT NULL DEFAULT 'personal'
    CHECK(scope IN ('personal','shared'));
ALTER TABLE memories ADD COLUMN scrub_pattern_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE memories ADD COLUMN scrub_counts TEXT;

CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
`

// migrationV1ToV2 adds the Expand signal columns (ADR-0013) and scopes the
// memories_au FTS trigger to the indexed text columns. Purely additive: no row
// rewrite, no re-fingerprint, no scrub baseline interaction — ALTER ADD COLUMN
// is O(1) metadata and the trigger swap is DDL-only with identical behaviour for
// text updates. Auto-applied at boot via the ladder; no `migrate` required.
//
// The trigger DROP/CREATE leaves the FTS *table* untouched, so a v0→v1→v2 DB
// that has not yet run `migrate --rescrub` keeps its trigram FTS; only the
// firing condition of the trigger changes.
const migrationV1ToV2 = `
ALTER TABLE memories ADD COLUMN expand_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE memories ADD COLUMN last_expanded_at INTEGER;

DROP TRIGGER IF EXISTS memories_au;
CREATE TRIGGER memories_au
AFTER UPDATE OF title, what, learned, tags ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, title, what, learned, tags)
    VALUES ('delete', OLD.rowid, OLD.title, OLD.what, OLD.learned, OLD.tags);
    INSERT INTO memories_fts(rowid, title, what, learned, tags)
    VALUES (NEW.rowid, NEW.title, NEW.what, NEW.learned, NEW.tags);
END;
`

// migrationV2ToV3 adds the Origin column (ADR-0016): memory provenance,
// 'manual' (default) or 'auto' for machine-composed session-end summaries.
// Purely additive — ALTER ADD COLUMN with a constant default is O(1) metadata,
// and existing rows backfill to 'manual' via the DEFAULT (every pre-v3 memory
// was authored by an explicit decision). The composite index serves the
// auto-summary recency read (recent-sessions) and origin-keyed eviction scan;
// it never touches FTS, the boot gate, or the scrub baseline.
const migrationV2ToV3 = `
ALTER TABLE memories ADD COLUMN origin TEXT NOT NULL DEFAULT 'manual'
    CHECK(origin IN ('manual','auto'));
CREATE INDEX IF NOT EXISTS idx_memories_origin_created ON memories(origin, created_at DESC);
`

// migrationV3ToV4 adds the file-provenance relation (ADR-0021 Phase 2): a new
// orthogonal table only, no touch to memories, FTS, the scrub baseline, or the
// boot gate. Purely additive — CREATE TABLE IF NOT EXISTS on a table no
// pre-v4 DB has. Auto-applied at boot via the ladder; no `migrate` required.
const migrationV3ToV4 = `
CREATE TABLE IF NOT EXISTS memory_files (
    session_id TEXT    NOT NULL,
    file_path  TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, file_path)
);
`

// migrationV4ToV5 flips the shared-context default (ADR-0028): scope now
// defaults to 'personal' so nothing leaves the local store implicitly. The
// backfill reinterprets every pre-v5 row as personal — correct because scope
// was never read before ADR-0028, so no historical 'shared' value was ever a
// deliberate share. Sharing becomes explicit via `share`/`--scope shared`.
// Purely a data rewrite of one column; no FTS, boot-gate, or scrub interaction.
const migrationV4ToV5 = `
UPDATE memories SET scope = 'personal';
`

// migrationV5ToV6 adds the memory lifecycle layer (ADR-0031/ADR-0030):
// decay/review (`review_after`), task_type-scoped pinning (`pinned`), and a
// soft-delete archive table (`archived_memories`) for supersede.
//
// review_after is deliberately NOT backfilled (D1) — every pre-v6 row lands
// on NULL, not `created_at + horizon[kind]`. Backfilling would mass-flag the
// entire legacy corpus `needs_review` on day one, which is pure noise; rows
// pick up a horizon the next time they are written (force-save, supersede)
// or explicitly reviewed (`mark_reviewed`). pinned defaults to 0 — no
// pre-migration row was ever pinned.
//
// archived_memories (D3) is an explicit 1:1 column mirror of memories plus
// archived_at — no FTS, no triggers. `SELECT *` was rejected because it
// silently drops any future ALTER'd column from the archive copy; the
// explicit list is checked at test time via a PRAGMA table_info parity test
// (D5) so schema drift between the two tables fails loud in CI, not silently
// at archive time.
const migrationV5ToV6 = `
ALTER TABLE memories ADD COLUMN review_after INTEGER;
ALTER TABLE memories ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;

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
    review_after          INTEGER,
    pinned                INTEGER NOT NULL DEFAULT 0,
    archived_at           INTEGER NOT NULL
);
`

// migrationV7ToV8 flips the FTS5 tokenizer from trigram to porter
// (decision #17): drop the trigram index + its sync triggers, recreate both
// at the v8 shape, and reindex from memories. Pure SQL, idempotent (IF
// EXISTS/IF NOT EXISTS + version gate skips at v8), and row-preserving
// (explicit rowid in the SELECT — no INSERT OR REPLACE on memories). SQLite
// DDL is transactional, so the rung either fully lands with its user_version
// bump or rolls back whole.
//
// The tokenizer flip moved here from store.Migrate so the boot ladder owns
// the flip once per DB at upgrade; `migrate` no longer touches FTS.
const migrationV7ToV8 = dropFTSTriggersAndTable + ftsSchemaV8 + reindexFromMemories

// ftsSchemaV8 is the FTS5 virtual table + sync triggers FROZEN at the shape
// rung 7→8 shipped with. It is a deliberate byte-copy of schema.go's FTSSchema
// as of v8 and must never be edited: a rung is history, so the SQL a given
// user_version transition executes has to stay fixed for every database that
// has not run it yet. Referencing the live FTSSchema instead would mean the
// next tokenizer or column change silently rewrites this rung — and if that
// change also ships as rung 8→9, a v7 database applies it twice while a v8
// database applies it once.
//
// A future FTS change belongs in a new rung plus schema.go, not here.
// TestMigrations_RungsDoNotEmbedLiveSchema enforces the split;
// TestInit_FreshMatchesMigratedShape then catches a schema.go change that
// forgot its rung.
const ftsSchemaV8 = `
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

-- FTS sync: UPDATE (delete old entry, insert new). Deliberately scoped to the
-- indexed text columns so metadata-only updates — the Expand signal increment
-- in particular — do NOT trigger a full FTS delete+reinsert. An UPDATE that
-- touches none of title/what/learned/tags has no business re-indexing FTS.
CREATE TRIGGER IF NOT EXISTS memories_au
AFTER UPDATE OF title, what, learned, tags ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, title, what, learned, tags)
    VALUES ('delete', OLD.rowid, OLD.title, OLD.what, OLD.learned, OLD.tags);
    INSERT INTO memories_fts(rowid, title, what, learned, tags)
    VALUES (NEW.rowid, NEW.title, NEW.what, NEW.learned, NEW.tags);
END;
`

// dropFTSTriggersAndTable tears down the pre-v8 trigram FTS index and its
// sync triggers before FTSSchema recreates them with the porter tokenizer.
// Concatenated FIRST inside migrationV7ToV8 (drops before CREATEs).
const dropFTSTriggersAndTable = `
DROP TRIGGER IF EXISTS memories_ai;
DROP TRIGGER IF EXISTS memories_ad;
DROP TRIGGER IF EXISTS memories_au;
DROP TABLE IF EXISTS memories_fts;
`

// reindexFromMemories backfills the recreated memories_fts from the memories
// table. The explicit rowid keeps the FTS5 external-content key aligned with
// the INTEGER rowid that the sync triggers write (no row reassignment).
const reindexFromMemories = `
INSERT INTO memories_fts(rowid, title, what, learned, tags)
SELECT rowid, title, what, learned, tags FROM memories;
`

// Migrate advances db's schema from its current user_version up to
// CurrentSchemaVersion by running each pending rung in order. Already-current
// databases return nil without touching anything. Each rung is wrapped in
// a transaction with the user_version bump, so partial failures leave the
// database on the prior version.
//
// Migrate does NOT initialize a brand-new database — callers should invoke
// the fresh-DDL path before reaching this (see Init).
func Migrate(db *sql.DB) error {
	v, err := readUserVersion(db)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if v >= m.to {
			continue
		}
		if v != m.from {
			return fmt.Errorf("schema version gap: db at %d, next migration is %d→%d", v, m.from, m.to)
		}
		if err := applyMigration(db, m); err != nil {
			return fmt.Errorf("migration %d→%d: %w", m.from, m.to, err)
		}
		v = m.to
	}
	return nil
}

// applyMigration runs one ladder rung atomically: BEGIN, exec rung SQL,
// bump user_version, COMMIT. PRAGMA user_version participates in the
// surrounding transaction (it writes to the database header within the
// txn boundary), so a rollback restores the prior version.
func applyMigration(db *sql.DB, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(m.sql); err != nil {
		return fmt.Errorf("exec migration sql: %w", err)
	}
	if m.fn != nil {
		if err := m.fn(tx); err != nil {
			return err
		}
	}
	// PRAGMA user_version cannot be parameterized; m.to is an int constant
	// we control, so direct interpolation is safe.
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.to)); err != nil {
		return fmt.Errorf("bump user_version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func readUserVersion(db *sql.DB) (int, error) {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	return v, nil
}

func setUserVersion(db *sql.DB, v int) error {
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", v)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}
	return nil
}

// migrationV6ToV7 carries the ADR-0033 newest-first ordering tiebreak: the
// three recency-serving indexes widen from 3 to 4 columns, ending in
// `created_at DESC, id DESC`.
//
// The three index redefinitions must DROP first. CREATE INDEX IF NOT EXISTS is
// a NO-OP against an index that already exists under the old definition, so an
// IF NOT EXISTS-only rung would leave upgraded databases on the 3-column shape
// while fresh ones got the 4-column shape — same user_version, different
// schema, nothing erroring. TestInit_FreshMatchesMigratedShape compares index
// DEFINITIONS (not just names) to keep that drift impossible to ship.
//
// The rung also drops idx_memories_task_type, which was redundant: task_type is
// the leftmost column of idx_memories_task_kind_created, so the composite
// already serves every task_type-only lookup on the same access path. The
// planner preferred the standalone index only because it is narrower, never
// because it was needed, and it cost a second B-tree maintained on every write.
// idx_memories_kind is NOT redundant and stays — kind is the composite's second
// column, so no prefix covers a kind-only lookup.
const migrationV6ToV7 = `
DROP INDEX IF EXISTS idx_memories_task_kind_created;
CREATE INDEX idx_memories_task_kind_created ON memories(task_type, kind, created_at DESC, id DESC);

DROP INDEX IF EXISTS idx_memories_created_at;
CREATE INDEX idx_memories_created_at ON memories(created_at DESC, id DESC);

DROP INDEX IF EXISTS idx_memories_origin_created;
CREATE INDEX idx_memories_origin_created ON memories(origin, created_at DESC, id DESC);

DROP INDEX IF EXISTS idx_memories_task_type;
`

// migrationV8ToV9 adds authored_at: pure provenance, distinct from
// created_at, for a memory's original authoring date. The two agree for a
// locally-authored row and diverge on import, where ImportShared re-stamps
// created_at to the local import time but carries the peer's authored_at
// forward. authored_at is never an ORDER BY key.
//
// Backfilled to created_at rather than left at the DEFAULT 0: SQLite has no
// ADD COLUMN ... DEFAULT (<other column>), so two statements per table. A
// bare 0 would misreport every pre-existing row as authored in 1970 once
// GetRow/List start projecting the column — created_at is the closest honest
// value for a row whose real authoring date was never recorded.
//
// archived_memories gets the same column to stay a mirror of memories; rung
// 13→14 drops that table.
const migrationV8ToV9 = `
ALTER TABLE memories ADD COLUMN authored_at INTEGER NOT NULL DEFAULT 0;
UPDATE memories SET authored_at = created_at;

ALTER TABLE archived_memories ADD COLUMN authored_at INTEGER NOT NULL DEFAULT 0;
UPDATE archived_memories SET authored_at = created_at;
`

// migrationV9ToV10 drops the never-wired pinned and review_after columns (both
// added at 5→6). No index, trigger, or view references them, so DROP COLUMN is
// safe. Rung 5→6 is frozen history and still adds them; this rung removes them.
const migrationV9ToV10 = `
ALTER TABLE memories DROP COLUMN pinned;
ALTER TABLE archived_memories DROP COLUMN pinned;
ALTER TABLE memories DROP COLUMN review_after;
ALTER TABLE archived_memories DROP COLUMN review_after;
`

// Normalization can erase punctuation and mix project names with content.
// Retain all existing fingerprints, but never infer ownership from them.
const migrationV10ToV11 = `
DROP INDEX idx_memories_fingerprint;
CREATE UNIQUE INDEX idx_memories_fingerprint ON memories(fingerprint, task_type, kind);
`

// migrationV12ToV13 adds the pairs an agent judges.
const migrationV12ToV13 = `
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

// migrationV13ToV14 drops the archive table from rung 5→6. Nothing ever wrote
// to it: a replaced or evicted memory is deleted for good.
const migrationV13ToV14 = `
DROP TABLE archived_memories;
`

// The review ticket belongs to the observed content, not the identity
// fingerprint. A change invalidates it even if the next edit reverts the first.
const migrationV14ToV15 = `
CREATE TABLE IF NOT EXISTS skill_rules (
    task_type TEXT NOT NULL,
    skill TEXT NOT NULL,
    revision TEXT NOT NULL,
    rule_id TEXT NOT NULL,
    ticket TEXT,
    text TEXT NOT NULL DEFAULT '',
    verdict TEXT NOT NULL CHECK(verdict IN ('pending','applicable','not_applicable','unsure','stale')),
    PRIMARY KEY(task_type, skill, rule_id)
);
CREATE INDEX IF NOT EXISTS idx_skill_rules_memory ON skill_rules(rule_id);
CREATE TRIGGER IF NOT EXISTS skill_rules_ad AFTER DELETE ON memories BEGIN
    DELETE FROM skill_rules WHERE rule_id = OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS skill_rules_au
AFTER UPDATE OF id,task_type,kind,scope,title,what,learned,tags ON memories
WHEN (OLD.id,OLD.task_type,OLD.kind,OLD.scope,OLD.title,OLD.what,OLD.learned,OLD.tags)
  IS NOT (NEW.id,NEW.task_type,NEW.kind,NEW.scope,NEW.title,NEW.what,NEW.learned,NEW.tags)
BEGIN
    UPDATE skill_rules SET verdict='stale', ticket=NULL WHERE rule_id = OLD.id;
END;
`

// migrationV15ToV16 brings back the pin that rung 9→10 dropped, now with a
// writer and two readers: mem_context order and session recap retention.
const migrationV15ToV16 = `
ALTER TABLE memories ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
`

// rekeyFingerprints replaces word-sorted fingerprints with ordered ones. Rows
// that now share an identity are all kept: the first takes the new key and
// OR IGNORE leaves the rest on their old one.
func rekeyFingerprints(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, task_type, kind, title, learned FROM memories ORDER BY created_at, id`)
	if err != nil {
		return fmt.Errorf("read memories: %w", err)
	}
	defer rows.Close()
	var keys [][2]string
	for rows.Next() {
		var id, taskType, kind, title, learned string
		if err := rows.Scan(&id, &taskType, &kind, &title, &learned); err != nil {
			return fmt.Errorf("scan memory: %w", err)
		}
		keys = append(keys, [2]string{Fingerprint(taskType, kind, title, learned), id})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read memories: %w", err)
	}
	for _, k := range keys {
		if _, err := tx.Exec(`UPDATE OR IGNORE memories SET fingerprint = ? WHERE id = ?`, k[0], k[1]); err != nil {
			return fmt.Errorf("rekey %s: %w", k[1], err)
		}
	}
	return nil
}
