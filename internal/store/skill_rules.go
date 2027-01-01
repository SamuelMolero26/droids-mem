package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// SkillRef names one project-relative skill definition and its observed version.
type SkillRef struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

type SkillRule struct {
	ID      string `json:"id"`
	Learned string `json:"learned"`
}

type SkillReview struct {
	SkillRule
	Skill  SkillRef `json:"skill"`
	Title  string   `json:"title"`
	What   string   `json:"what"`
	Tags   string   `json:"tags"`
	Scope  string   `json:"scope"`
	Ticket string   `json:"ticket"`
}

type SkillBundle struct {
	Rules      []SkillRule `json:"rules"`
	Incomplete bool        `json:"incomplete"`
}

var ErrSkillReview = errors.New("missing, stale or already decided skill review")

func (s *Store) checkSkill(ref SkillRef) error {
	if s.Project() == "" || ref.Path == "" || ref.Revision == "" {
		return errors.New("a bound project and versioned skill are required")
	}
	return nil
}

// BeginSkillReview (re)assigns a rule, suspending any previous verdict.
// Read and issue the single-use ticket under the same write lock.
func (s *Store) BeginSkillReview(ctx context.Context, ref SkillRef, id string) (*SkillReview, error) {
	if err := s.checkSkill(ref); err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	r := &SkillReview{Skill: ref}
	err = withTx(ctx, conn, "IMMEDIATE", "start skill review", func() error {
		err := conn.QueryRowContext(ctx, `
			SELECT id,title,what,learned,tags,scope FROM memories
			WHERE id=? AND task_type=? AND kind='user_rule'`, id, s.Project()).
			Scan(&r.ID, &r.Title, &r.What, &r.Learned, &r.Tags, &r.Scope)
		if err != nil {
			return fmt.Errorf("read project rule: %w", err)
		}
		return conn.QueryRowContext(ctx, `
			INSERT INTO skill_rules(task_type,skill,revision,rule_id,ticket,verdict)
			VALUES(?,?,?,?,lower(hex(randomblob(16))),'pending')
			ON CONFLICT(task_type,skill,rule_id) DO UPDATE SET
			    revision=excluded.revision,ticket=excluded.ticket,verdict='pending'
			RETURNING ticket`, s.Project(), ref.Path, ref.Revision, id).Scan(&r.Ticket)
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// JudgeSkillRule consumes a ticket only if both sides are still current.
func (s *Store) JudgeSkillRule(ctx context.Context, ref SkillRef, id, ticket, verdict string) error {
	if err := s.checkSkill(ref); err != nil {
		return err
	}
	switch verdict {
	case "applicable", "not_applicable", "unsure":
	default:
		return &ValidationError{Field: "verdict", Message: "expected applicable, not_applicable or unsure"}
	}
	var one int
	err := s.db.QueryRowContext(ctx, `
		UPDATE skill_rules SET verdict=?, ticket=NULL
		WHERE task_type=? AND skill=? AND revision=? AND rule_id=? AND ticket=? AND verdict='pending'
		RETURNING 1`, verdict, s.Project(), ref.Path, ref.Revision, id, ticket).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSkillReview
	}
	return err
}

// SkillRules selects exact live approvals before limiting, in a single snapshot.
// Unlike Get, automatic delivery is not evidence of an intentional expansion.
func (s *Store) SkillRules(ctx context.Context, ref SkillRef) (*SkillBundle, error) {
	if err := s.checkSkill(ref); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id,m.learned FROM skill_rules r
		JOIN memories m ON m.id=r.rule_id AND m.task_type=r.task_type AND m.kind='user_rule'
		WHERE r.task_type=? AND r.skill=? AND r.revision=? AND r.verdict='applicable'
		ORDER BY r.rule_id LIMIT ?`, s.Project(), ref.Path, ref.Revision, maxAlwaysTierUserRules+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &SkillBundle{Rules: []SkillRule{}}
	for rows.Next() {
		if len(out.Rules) == maxAlwaysTierUserRules {
			out.Incomplete = true
			break
		}
		var rule SkillRule
		if err := rows.Scan(&rule.ID, &rule.Learned); err != nil {
			return nil, err
		}
		out.Rules = append(out.Rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Escaping can grow a rule sixfold, still within budget for any single one.
	for len(out.Rules) > 1 {
		if b, err := json.Marshal(out); err != nil || len(b) < MaxContextResponseBytes {
			return out, err
		}
		out.Rules, out.Incomplete = out.Rules[:len(out.Rules)-1], true
	}
	return out, nil
}
