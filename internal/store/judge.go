package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A related lesson shares at least 7/20 of its tokens with the new one. There
// is no upper cutoff: a reversal can share every token.
// ponytail: fixed floor, unmeasured against labelled corpora; tune it there.
const (
	relatedFloorNum = 7
	relatedFloorDen = 20
	relatedLimit    = 3

	// Bounds on what reads attach, so connections never crowd out lessons.
	pendingReviewLimit = 3
	connectionLimit    = 5
)

const (
	verdictPending    = "pending"
	verdictCompatible = "compatible"
	verdictConflicts  = "conflicts"
	verdictSupersedes = "supersedes"
	verdictUnsure     = "unsure"
	verdictStale      = "stale"
)

// Related is the short evidence a save returns for a lesson to judge.
type Related struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Snippet string `json:"learned_preview"`
}

// Connection is a judged or pending neighbour of one memory.
type Connection struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Verdict string `json:"verdict"`
}

// PendingReview is a pair nobody has judged yet; ID is the newer lesson.
type PendingReview struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	OtherID    string `json:"other_id"`
	OtherTitle string `json:"other_title"`
}

type scored struct {
	ID           string
	Inter, Union int
	Title        string
	Learned      string
}

// selectRelated keeps the three most similar candidates at or above the floor,
// ties by id. Integer arithmetic, mirroring Candidates.lean.
func selectRelated(cands []scored) []scored {
	var out []scored
	for _, c := range cands {
		if c.Union > 0 && relatedFloorDen*c.Inter >= relatedFloorNum*c.Union {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.Inter*a.Union, a.Inter*b.Union), cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
	})
	return out[:min(len(out), relatedLimit)]
}

// relatedConn pulls the top BM25 candidates of the same project, kind and scope
// and ranks them by token-set similarity of the claim (title and learned). The supersedes target is excluded: it
// is about to be replaced.
func relatedConn(ctx context.Context, conn *sql.Conn, req SaveRequest) ([]scored, error) {
	if req.Kind == "session_summary" {
		return nil, nil
	}
	terms, _ := dedupeTokens(req.Title + " " + req.What + " " + req.Learned + " " + req.Tags)
	reqTokens := tokenSet(req.Title + " " + req.Learned)
	if len(terms) == 0 {
		return nil, nil
	}
	rows, err := conn.QueryContext(ctx, `
		SELECT m.id, m.title, m.learned
		FROM memories_fts fts
		JOIN memories m ON m.rowid = fts.rowid
		WHERE memories_fts MATCH ?
		AND m.task_type = ? AND m.kind = ? AND m.scope = ?
		AND m.id != ?
		ORDER BY bm25(memories_fts, 3, 1, 2, 1)
		LIMIT ?
	`, ftsOrQuery(terms), req.TaskType, req.Kind, req.Scope, req.Supersedes, bm25CandidateLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cands []scored
	for rows.Next() {
		var c scored
		if err := rows.Scan(&c.ID, &c.Title, &c.Learned); err != nil {
			return nil, err
		}
		tokens := tokenSet(c.Title + " " + c.Learned)
		for t := range tokens {
			if _, ok := reqTokens[t]; ok {
				c.Inter++
			}
		}
		c.Union = len(reqTokens) + len(tokens) - c.Inter
		cands = append(cands, c)
	}
	return selectRelated(cands), rows.Err()
}

// conflictsColumn is a select-list expression over a memories row aliased m.
const conflictsColumn = `(SELECT group_concat(CASE WHEN p.new_id = m.id THEN p.old_id ELSE p.new_id END, ' ')
	FROM memory_pairs p WHERE p.verdict = 'conflicts' AND (p.new_id = m.id OR p.old_id = m.id))`

func conflictIDs(list sql.NullString) []string {
	ids := strings.Fields(list.String)
	slices.Sort(ids)
	if len(ids) == 0 {
		return nil
	}
	return ids[:min(len(ids), connectionLimit)]
}

func (s *Store) connections(ctx context.Context, id string) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.title, p.verdict
		FROM memory_pairs p
		JOIN memories m ON m.id = CASE WHEN p.new_id = ?1 THEN p.old_id ELSE p.new_id END
		WHERE (p.new_id = ?1 OR p.old_id = ?1) AND p.verdict IN ('pending','conflicts')
		ORDER BY p.verdict, m.id
		LIMIT ?2`, id, connectionLimit)
	if err != nil {
		return nil, fmt.Errorf("connections: %w", err)
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		var c Connection
		if err := rows.Scan(&c.ID, &c.Title, &c.Verdict); err != nil {
			return nil, fmt.Errorf("scan connection: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func pendingReviewsConn(ctx context.Context, conn *sql.Conn, taskType string) ([]PendingReview, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT n.id, n.title, o.id, o.title
		FROM memory_pairs p
		JOIN memories n ON n.id = p.new_id
		JOIN memories o ON o.id = p.old_id
		WHERE p.verdict = 'pending' AND n.task_type = ?
		ORDER BY p.created_at DESC, n.id DESC, o.id
		LIMIT ?`, taskType, pendingReviewLimit)
	if err != nil {
		return nil, fmt.Errorf("pending reviews: %w", err)
	}
	defer rows.Close()
	var out []PendingReview
	for rows.Next() {
		var p PendingReview
		if err := rows.Scan(&p.ID, &p.Title, &p.OtherID, &p.OtherTitle); err != nil {
			return nil, fmt.Errorf("scan pending review: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type JudgeRequest struct {
	ID        string `json:"id"` // for supersedes, the lesson that stays
	OtherID   string `json:"other_id"`
	Verdict   string `json:"verdict"`
	Confirmed bool   `json:"confirmed"`
}

type JudgeResponse struct {
	State   string `json:"state"` // pending | compatible | conflicts | retired
	Retired string `json:"retired,omitempty"`
}

// transition is the whole verdict policy, mirroring Judgment.lean. ok is false
// for a rejected action.
func transition(state, verdict string, confirmed bool) (next string, ok bool) {
	switch {
	case verdict == verdictUnsure:
		return state, true
	case state == verdictCompatible:
		return state, verdict == verdictCompatible
	case verdict == verdictSupersedes:
		return "retired", confirmed
	case verdict == verdictCompatible:
		return verdictCompatible, state == verdictPending
	default:
		return verdictConflicts, verdict == verdictConflicts
	}
}

// Judge records the agent's verdict on two lessons of one project, kind and
// scope. Editing either one marks a judged pair stale, so a verdict formed on
// the old text is rejected once.
func (s *Store) Judge(ctx context.Context, req JudgeRequest) (*JudgeResponse, error) {
	switch req.Verdict {
	case verdictCompatible, verdictConflicts, verdictSupersedes, verdictUnsure:
	default:
		return nil, &ValidationError{Field: "verdict", Message: "must be one of: compatible, conflicts, supersedes, unsure"}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire conn: %w", err)
	}
	defer conn.Close()

	var resp *JudgeResponse
	var stale bool
	err = withTx(ctx, conn, "IMMEDIATE", "judge", func() error {
		var project string
		err := conn.QueryRowContext(ctx, `
			SELECT n.task_type FROM memories n
			JOIN memories o ON o.id != n.id AND o.task_type = n.task_type AND o.kind = n.kind AND o.scope = n.scope
			WHERE n.id = ? AND o.id = ? AND n.kind != 'session_summary'`,
			req.ID, req.OtherID).Scan(&project)
		if errors.Is(err, sql.ErrNoRows) {
			return &ValidationError{Field: "other_id", Code: "invalid_target",
				Message: "need two existing lessons of the same project, kind and scope"}
		}
		if err != nil {
			return fmt.Errorf("read lessons: %w", err)
		}
		if err := s.checkProject(project); err != nil {
			return err
		}
		newID, oldID, state := req.ID, req.OtherID, verdictPending
		err = conn.QueryRowContext(ctx, `
			SELECT new_id, old_id, verdict FROM memory_pairs
			WHERE (new_id = ?1 AND old_id = ?2) OR (new_id = ?2 AND old_id = ?1)`,
			req.ID, req.OtherID).Scan(&newID, &oldID, &state)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read pair: %w", err)
		}
		if state == verdictStale {
			// Commit the removal, then reject.
			stale = true
			if _, err := conn.ExecContext(ctx, `DELETE FROM memory_pairs WHERE new_id = ? AND old_id = ?`, newID, oldID); err != nil {
				return fmt.Errorf("clear stale pair: %w", err)
			}
			return nil
		}

		next, ok := transition(state, req.Verdict, req.Confirmed)
		if !ok {
			msg := "pair already judged " + state
			if req.Verdict == verdictSupersedes && state != verdictCompatible {
				msg = "supersedes deletes the other lesson: confirm with the user, then set confirmed=true"
			}
			return &ValidationError{Field: "verdict", Code: "rejected_verdict", Message: msg}
		}
		resp = &JudgeResponse{State: next}
		if next == "retired" {
			resp.Retired = req.OtherID
			_, err = conn.ExecContext(ctx, `DELETE FROM memories WHERE id = ?`, req.OtherID)
		} else {
			_, err = conn.ExecContext(ctx, `
				INSERT INTO memory_pairs(new_id, old_id, verdict, created_at) VALUES (?, ?, ?, ?)
				ON CONFLICT(new_id, old_id) DO UPDATE SET verdict = excluded.verdict`,
				newID, oldID, next, time.Now().Unix())
		}
		if err != nil {
			return fmt.Errorf("apply verdict: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if stale {
		return nil, &ValidationError{Field: "other_id", Code: "stale_pair", Retryable: true,
			Message: "a lesson changed since this pair was surfaced; mem_get both, then judge again"}
	}
	return resp, nil
}
