package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// SkillRef names one project-relative skill definition and its observed version.
type SkillRef struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

// MaxSkillRuleBytes bounds everything one skill adds to a prompt, about 40
// tokens. The skill pays for it on every use, for the rest of the session.
const MaxSkillRuleBytes = 160

// maxSkillReviewIDs keeps withdrawn approvals from filling a response.
const maxSkillReviewIDs = 10

// SkillRule is an approved instruction, without the story behind it.
type SkillRule struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type SkillReview struct {
	ID      string   `json:"id"`
	Learned string   `json:"learned"`
	Skill   SkillRef `json:"skill"`
	Title   string   `json:"title"`
	What    string   `json:"what"`
	Tags    string   `json:"tags"`
	Scope   string   `json:"scope"`
	Ticket  string   `json:"ticket"`
}

type SkillBundle struct {
	Rules []SkillRule `json:"rules"`
	// NeedsReview lists the first rules whose decision is unfinished, no longer
	// counts, or contradicts another approved rule.
	NeedsReview      []string `json:"needs_review"`
	NeedsReviewTotal int      `json:"needs_review_total"`
}

// PromptText is what a host shows the agent: nothing when there are no rules.
func (b *SkillBundle) PromptText() string {
	if len(b.Rules) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("Approved rules:\n")
	for _, rule := range b.Rules {
		out.WriteString("- " + rule.Text + "\n")
	}
	return out.String()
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
// text is what an applicable rule tells the agent; empty means the whole rule.
// An approval that would overflow the skill's budget fails and keeps the ticket,
// so delivery never has to drop a rule.
func (s *Store) JudgeSkillRule(ctx context.Context, ref SkillRef, id, ticket, verdict, text string) error {
	if err := s.checkSkill(ref); err != nil {
		return err
	}
	switch verdict {
	case "applicable", "not_applicable", "unsure":
	default:
		return &ValidationError{Field: "verdict", Message: "expected applicable, not_applicable or unsure"}
	}
	text = strings.Join(strings.Fields(text), " ")
	if text != "" && verdict != "applicable" {
		return &ValidationError{Field: "text", Message: "only an applicable rule has a text", Retryable: true}
	}
	if err := checkIdentifierForSecrets("text", text); err != nil {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return withTx(ctx, conn, "IMMEDIATE", "judge skill rule", func() error {
		if text == "" && verdict == "applicable" {
			err := conn.QueryRowContext(ctx, `SELECT learned FROM memories WHERE id=?`, id).Scan(&text)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read rule: %w", err)
			}
			text = strings.Join(strings.Fields(text), " ")
		}
		var one int
		err := conn.QueryRowContext(ctx, `
			UPDATE skill_rules SET verdict=?, ticket=NULL, text=?
			WHERE task_type=? AND skill=? AND revision=? AND rule_id=? AND ticket=? AND verdict='pending'
			RETURNING 1`, verdict, text, s.Project(), ref.Path, ref.Revision, id, ticket).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSkillReview
		}
		if err != nil {
			return err
		}
		bundle, err := skillRulesConn(ctx, conn, s.Project(), ref)
		if err != nil {
			return err
		}
		if verdict == "applicable" && !slices.ContainsFunc(bundle.Rules, func(r SkillRule) bool { return r.ID == id }) {
			return &ValidationError{Code: "rule_conflict", Field: "verdict", Retryable: true,
				Message:    "this rule is marked as conflicting with another rule approved for this skill",
				Suggestion: "judge one of the two not_applicable, or replace one of them; the ticket is still valid"}
		}
		if size := len(bundle.PromptText()); size > MaxSkillRuleBytes {
			return &ValidationError{Field: "text", Limit: MaxSkillRuleBytes, Actual: size, Retryable: true,
				Message: fmt.Sprintf("this skill's approved rules would take %d bytes, %d over the limit",
					size, size-MaxSkillRuleBytes),
				Suggestion: `pass --text "..." with only the instruction; the ticket is still valid`}
		}
		return nil
	})
}

// SkillRules selects exact live approvals in a single snapshot. Assigned rules
// without a current decision, and both sides of a recorded conflict, are
// reported, never delivered.
// Unlike Get, automatic delivery is not evidence of an intentional expansion.
func (s *Store) SkillRules(ctx context.Context, ref SkillRef) (*SkillBundle, error) {
	if err := s.checkSkill(ref); err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return skillRulesConn(ctx, conn, s.Project(), ref)
}

func skillRulesConn(ctx context.Context, conn *sql.Conn, project string, ref SkillRef) (*SkillBundle, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT r.rule_id,r.text,r.verdict='applicable' AND r.revision=? AND NOT EXISTS (
		    SELECT 1 FROM memory_pairs p JOIN skill_rules o
		      ON o.rule_id = CASE p.new_id WHEN r.rule_id THEN p.old_id ELSE p.new_id END
		    WHERE p.verdict='conflicts' AND (p.new_id=r.rule_id OR p.old_id=r.rule_id)
		      AND o.task_type=r.task_type AND o.skill=r.skill
		      AND o.revision=r.revision AND o.verdict='applicable')
		FROM skill_rules r
		JOIN memories m ON m.id=r.rule_id AND m.task_type=r.task_type AND m.kind='user_rule'
		WHERE r.task_type=? AND r.skill=? AND r.verdict NOT IN ('not_applicable','unsure')
		ORDER BY r.rule_id`, ref.Revision, project, ref.Path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &SkillBundle{Rules: []SkillRule{}, NeedsReview: []string{}}
	for rows.Next() {
		var rule SkillRule
		var live bool
		if err := rows.Scan(&rule.ID, &rule.Text, &live); err != nil {
			return nil, err
		}
		if live {
			out.Rules = append(out.Rules, rule)
			continue
		}
		out.NeedsReviewTotal++
		if len(out.NeedsReview) < maxSkillReviewIDs {
			out.NeedsReview = append(out.NeedsReview, rule.ID)
		}
	}
	return out, rows.Err()
}
