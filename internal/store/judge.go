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
	"unicode"
)

// A related lesson shares at least 8/20 of the smaller claim's character
// pieces. Measuring against the smaller one keeps a long rewrite of a short
// rule visible. There is no upper cutoff: a reversal can share every piece.
//
// The floor is derived, not picked. Sweeping num/20 over
// testdata/related_tuning.jsonl, 8/20 is the lowest step meeting
// TestRelated_LabelledLanguages' bars (at least 22/24 related found per set,
// at most 4 unrelated suggested): 7/20 already suggests 5 tuning pairs. At
// 8/20 the held-out set finds 23/24 with no noise, where 9/20 finds 22/24 —
// the extra step only clears the tuning set's two most similar unrelated
// pairs (ratios .40 and .44) at the cost of a held-out related pair. A false
// suggestion costs one judge call; a missed pair is never surfaced at all,
// so recall breaks the tie. Re-run that sweep before moving this number;
// do not tune on heldout. Candidates.lean mirrors the floor and its cap.
const (
	relatedFloorNum = 8
	relatedFloorDen = 20

	// relatedLimit is a surfacing policy, not a measurement: a save returns
	// at most three pairs for the agent to judge (Candidates.lean .take 3).
	// pendingReviewLimit is the same budget on reads, so a context bundle
	// never asks for more judgements than a save does.
	relatedLimit       = 3
	pendingReviewLimit = relatedLimit

	// connectionLimit reuses the codebase's one-page size (defaultSearchLimit,
	// also the Neighbors default) instead of a second bare 5: conflict lists
	// attached to a row are one page of ids, never the whole neighbourhood.
	connectionLimit = defaultSearchLimit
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
	ID          string
	Inter, Size int // shared pieces, and pieces of the smaller claim
	Title       string
	Learned     string
}

// selectRelated keeps the three most similar candidates at or above the floor,
// ties by id. Integer arithmetic, mirroring Candidates.lean.
func selectRelated(cands []scored) []scored {
	var out []scored
	for _, c := range cands {
		if c.Size > 0 && relatedFloorDen*c.Inter >= relatedFloorNum*c.Size {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.Inter*a.Size, a.Inter*b.Size), cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
	})
	return out[:min(len(out), relatedLimit)]
}

// relatedConn scores every lesson of the same project, kind and scope. It does
// not prefilter with FTS: the tokenizer does not split every script, and a
// lesson it misses could never be judged. The supersedes target is excluded.
// ponytail: linear in one project-kind bucket; prefilter if saves get slow.
func relatedConn(ctx context.Context, conn *sql.Conn, req SaveRequest) ([]scored, error) {
	if req.Kind == "session_summary" {
		return nil, nil
	}
	mine := grams(req.Title + " " + req.Learned)
	rows, err := conn.QueryContext(ctx, `
		SELECT id, title, learned FROM memories
		WHERE task_type = ? AND kind = ? AND scope = ? AND id != ?`,
		req.TaskType, req.Kind, req.Scope, req.Supersedes)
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
		theirs := grams(c.Title + " " + c.Learned)
		for g := range theirs {
			if _, ok := mine[g]; ok {
				c.Inter++
			}
		}
		c.Size = min(len(mine), len(theirs))
		cands = append(cands, c)
	}
	return selectRelated(cands), rows.Err()
}

// grams cuts each word into overlapping pieces of three characters, padded so
// short words count. It needs no word list or stemmer: "flag" and "flags"
// overlap in any language. Scripts written without spaces use pairs.
func grams(s string) map[string]struct{} {
	set := map[string]struct{}{}
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	for _, w := range words {
		runes, size := []rune(" "+w+" "), 3
		if first := []rune(w)[0]; unicode.In(first, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai) {
			runes, size = []rune(w), 2
		}
		for i := 0; i+size <= len(runes); i++ {
			set[string(runes[i:i+size])] = struct{}{}
		}
	}
	return set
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

// previewChars cuts a lesson or title quoted inside another response.
const previewChars = 120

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
	var err error
	if req.ID, err = s.resolveID(ctx, "id", req.ID); err != nil {
		return nil, err
	}
	if req.OtherID, err = s.resolveID(ctx, "other_id", req.OtherID); err != nil {
		return nil, err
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
			if err := keepPinConn(ctx, conn, req.ID, req.OtherID); err != nil {
				return err
			}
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
