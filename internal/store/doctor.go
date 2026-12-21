package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

// Growth warning thresholds (ADR-0010). The first two fire at 80% of a ceiling so
// the operator hears about growth before it degrades anything.
const (
	// warnDBSizeBytes: 80% of the PRD §3.2 25 MB storage target.
	warnDBSizeBytes = 20 * 1024 * 1024
	// warnRowCount: 80% of the ~10k-row ceiling similarity ranking
	// was tuned for.
	warnRowCount = 8000
	// warnContextTokens is about twice the largest bundle seen in real use.
	// Counts per tier are capped, so only long lessons can reach it.
	warnContextTokens = 10_000
	// doctorContextProjects bounds the report to the costliest projects.
	doctorContextProjects = 5
)

// ContextTokens estimates what one default mem_context call costs an agent.
// Total also covers the envelope, so it exceeds the two tiers combined.
type ContextTokens struct {
	TaskType string `json:"task_type"`
	Total    int    `json:"total"`
	Always   int    `json:"always"`
	Browse   int    `json:"browse"`
}

// estimateTokens uses the ratio measured on real bundles with Claude Sonnet:
// 2.3 to 2.6 bytes per token. Structured JSON is far denser than prose, so the
// common bytes/4 rule reports little more than half the real cost.
func estimateTokens(bytes int) int { return bytes * 10 / 24 }

type DoctorReport struct {
	Status      string `json:"status"`
	IntegrityOK bool   `json:"integrity_ok"`
	Rebuilt     bool   `json:"rebuilt"`
	Optimized   bool   `json:"optimized"`
	Vacuumed    bool   `json:"vacuumed"`
	BytesBefore int64  `json:"bytes_before"`
	BytesAfter  int64  `json:"bytes_after"`
	BytesFreed  int64  `json:"bytes_freed"`
	TotalRows   int64  `json:"total_rows"`
	// ContextTokens lists the costliest projects, highest first.
	ContextTokens []ContextTokens `json:"context_tokens_est,omitempty"`
	Warnings      []string        `json:"warnings,omitempty"`
	IntegrityErr  string          `json:"integrity_error,omitempty"`
}

// Doctor runs FTS integrity-check, rebuilds the FTS index if divergent,
// optimizes it, and VACUUMs the database. Returns a structured report.
//
// dbPath is needed only to stat the file before/after for bytes_freed.
//
// ctx is threaded into every statement: VACUUM rewrites the whole database and
// on a large corpus is by far the longest operation this binary runs, so a
// caller that gives up must be able to stop it.
func (s *Store) Doctor(ctx context.Context, dbPath string) (*DoctorReport, error) {
	rep := &DoctorReport{Status: "ok"}

	if info, err := os.Stat(dbPath); err == nil {
		rep.BytesBefore = info.Size()
	}

	// integrity-check raises an error if the FTS index is out of sync with
	// the base table. We capture and report rather than failing the call.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO memories_fts(memories_fts) VALUES('integrity-check')`); err != nil {
		rep.IntegrityOK = false
		rep.IntegrityErr = err.Error()
		if _, rerr := s.db.ExecContext(ctx, `INSERT INTO memories_fts(memories_fts) VALUES('rebuild')`); rerr != nil {
			return nil, fmt.Errorf("rebuild fts: %w", rerr)
		}
		rep.Rebuilt = true
	} else {
		rep.IntegrityOK = true
	}

	if _, err := s.db.ExecContext(ctx, `INSERT INTO memories_fts(memories_fts) VALUES('optimize')`); err != nil {
		return nil, fmt.Errorf("optimize fts: %w", err)
	}
	rep.Optimized = true

	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return nil, fmt.Errorf("vacuum: %w", err)
	}
	rep.Vacuumed = true

	if info, err := os.Stat(dbPath); err == nil {
		rep.BytesAfter = info.Size()
		rep.BytesFreed = rep.BytesBefore - rep.BytesAfter
	}

	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memories`).Scan(&rep.TotalRows); err != nil {
		return nil, fmt.Errorf("count memories: %w", err)
	}

	rep.Warnings = growthWarnings(rep.BytesAfter, rep.TotalRows)

	// Rows over the combined cap predate it or arrived via import. length() on
	// TEXT counts characters, so cast to BLOB to measure bytes like Save does.
	var oversized int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM memories
		WHERE length(CAST(title AS BLOB)) + length(CAST(what AS BLOB))
		    + length(CAST(learned AS BLOB)) + length(CAST(tags AS BLOB)) > ?
	`, MaxMemoryPayloadBytes).Scan(&oversized); err != nil {
		return nil, fmt.Errorf("count oversized memories: %w", err)
	}
	if oversized > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"%d memories exceed the %d-byte payload cap; shorten each with `mem_save --supersedes <id>`",
			oversized, MaxMemoryPayloadBytes))
	}

	costs, err := s.contextTokens(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range costs {
		if c.Total > warnContextTokens {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf(
				"mem_context for %q costs ~%d tokens per call, over the %d-token warning threshold; shorten its newest user_rule and session_summary lessons",
				c.TaskType, c.Total, warnContextTokens))
		}
	}
	rep.ContextTokens = costs[:min(len(costs), doctorContextProjects)]

	return rep, nil
}

// contextTokens sizes every project's default bundle, costliest first.
func (s *Store) contextTokens(ctx context.Context) ([]ContextTokens, error) {
	types, err := s.ListTaskTypes(ctx)
	if err != nil {
		return nil, err
	}
	costs := make([]ContextTokens, 0, len(types))
	for _, tt := range types {
		resp, err := s.Context(ctx, ContextRequest{TaskType: tt.TaskType})
		if err != nil {
			if _, ok := errors.AsType[*ValidationError](err); ok {
				continue // a name predating the slug rule; agents cannot load it either
			}
			return nil, fmt.Errorf("size context for %s: %w", tt.TaskType, err)
		}
		resp.TrimForAgent()
		var sizes [3]int
		for i, v := range []any{resp, []any{resp.LastSession, resp.UserRules}, resp.Browse} {
			b, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("size context for %s: %w", tt.TaskType, err)
			}
			sizes[i] = len(ShortenIDs(b))
		}
		costs = append(costs, ContextTokens{
			TaskType: tt.TaskType,
			Total:    estimateTokens(sizes[0]), Always: estimateTokens(sizes[1]), Browse: estimateTokens(sizes[2]),
		})
	}
	slices.SortStableFunc(costs, func(a, b ContextTokens) int { return b.Total - a.Total })
	return costs, nil
}

// growthWarnings implements the ADR-0010 observability checks: no automatic
// retention exists for knowledge kinds, so doctor is where growth becomes
// visible before it degrades anything.
func growthWarnings(dbBytes, totalRows int64) []string {
	var warns []string
	if dbBytes > warnDBSizeBytes {
		warns = append(warns, fmt.Sprintf(
			"database is %d bytes, over the %d-byte warning threshold (80%% of the 25 MB target); review with `prune --suggest-dupes`",
			dbBytes, int64(warnDBSizeBytes)))
	}
	if totalRows > warnRowCount {
		warns = append(warns, fmt.Sprintf(
			"%d memories, over the %d-row warning threshold; similarity ranking was tuned for <10k rows — review with `prune --suggest-dupes`",
			totalRows, warnRowCount))
	}
	return warns
}
