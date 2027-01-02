package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// maxPins bounds pins per project and kind. It matches the rule slots of
// mem_context, so every pinned rule is always shown in full.
const maxPins = maxAlwaysTierUserRules

// Pin identifies a pinned memory. A pinned user_rule fills the first rule slots
// of mem_context; a pinned session_summary is never deleted automatically.
type Pin struct {
	ID       string `json:"id"`
	TaskType string `json:"task_type"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
}

// Pin sets or clears the pin on one memory, or returns nil when it does not
// exist. Agents and operators both use it. The limit per project and kind is what
// keeps a pin meaningful, and a full set is refused, never rotated.
func (s *Store) Pin(ctx context.Context, id string, pinned bool) (*Pin, error) {
	id, err := s.resolveID(ctx, "id", id)
	if err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire conn: %w", err)
	}
	defer conn.Close()
	p := &Pin{}
	err = withTx(ctx, conn, "IMMEDIATE", "pin", func() error {
		err := conn.QueryRowContext(ctx, `SELECT id, task_type, kind, title FROM memories WHERE id = ?`, id).
			Scan(&p.ID, &p.TaskType, &p.Kind, &p.Title)
		if errors.Is(err, sql.ErrNoRows) {
			p = nil
			return nil
		}
		if err != nil {
			return fmt.Errorf("read memory: %w", err)
		}
		if err := s.checkProject(p.TaskType); err != nil {
			return err
		}
		if pinned {
			if err := checkPinConn(ctx, conn, p); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE memories SET pinned = ? WHERE id = ?`, pinned, id); err != nil {
			return fmt.Errorf("set pin: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func checkPinConn(ctx context.Context, conn *sql.Conn, p *Pin) error {
	if p.Kind != "user_rule" && p.Kind != "session_summary" {
		return &ValidationError{Code: "pin_kind", Field: "id",
			Message:    "only a user_rule or a session_summary can be pinned",
			Suggestion: "lessons are never deleted automatically; if it must always be shown, save it as a user_rule"}
	}
	rows, err := conn.QueryContext(ctx, `
		SELECT id, title FROM memories
		WHERE task_type = ? AND kind = ? AND pinned = 1 AND id <> ?
		ORDER BY created_at, id`, p.TaskType, p.Kind, p.ID)
	if err != nil {
		return fmt.Errorf("read pins: %w", err)
	}
	defer rows.Close()
	var others []string
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return fmt.Errorf("scan pin: %w", err)
		}
		others = append(others, fmt.Sprintf("%s (%s)", ShortID(id), snippet(title, browseSnippetChars)))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read pins: %w", err)
	}
	if len(others) >= maxPins {
		return &ValidationError{Code: "pin_limit", Field: "id", Limit: maxPins, Actual: len(others),
			Message:    fmt.Sprintf("%s already has %d pinned %s memories", p.TaskType, len(others), p.Kind),
			Suggestion: "ask the user which one to unpin: " + strings.Join(others, "; ")}
	}
	return nil
}

// keepPinConn moves the pin of a memory that is about to be replaced.
func keepPinConn(ctx context.Context, conn *sql.Conn, newID, oldID string) error {
	if _, err := conn.ExecContext(ctx, `
		UPDATE memories SET pinned = 1 WHERE id = ? AND EXISTS (
			SELECT 1 FROM memories o WHERE o.id = ? AND o.pinned = 1
			AND o.kind = memories.kind AND o.task_type = memories.task_type AND o.scope = memories.scope)`,
		newID, oldID); err != nil {
		return fmt.Errorf("keep pin: %w", err)
	}
	return nil
}

// Pins lists the pinned memories, by project.
func (s *Store) Pins(ctx context.Context) ([]Pin, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, task_type, kind, title FROM memories
		WHERE pinned = 1 AND (? IS NULL OR task_type = ?)
		ORDER BY task_type, kind, created_at DESC, id DESC`, s.project, s.project)
	if err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	defer rows.Close()
	out := []Pin{}
	for rows.Next() {
		var p Pin
		if err := rows.Scan(&p.ID, &p.TaskType, &p.Kind, &p.Title); err != nil {
			return nil, fmt.Errorf("scan pin: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
