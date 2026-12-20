package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func projectSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if !reTaskType.MatchString(name) || len(name) > MaxTaskTypeLen || checkIdentifierForSecrets("task_type", name) != nil {
		return ""
	}
	return name
}

// ResolveWorkspace reserves a new project name for one canonical Git common
// directory. A legacy name with rows but no provenance requires operator
// selection. The conditional insert also serializes competing first opens.
func (s *Store) ResolveWorkspace(ctx context.Context, name, commonDir string) (string, error) {
	project := projectSlug(name)
	if project == "" || commonDir == "" {
		return "", errors.New("missing or invalid workspace project")
	}
	key := "project.root." + project
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(commonDir)))
	var owner string
	read := func() error {
		return s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&owner)
	}
	err := read()
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO meta(key, value)
			SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM memories WHERE task_type = ?)
			ON CONFLICT(key) DO NOTHING`, key, want, project)
		if err != nil {
			return "", fmt.Errorf("bind workspace: %w", err)
		}
		err = read()
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read workspace binding: %w", err)
	}
	if owner != want {
		return "", errors.New("ambiguous project: select DROIDS_MEM_PROJECT explicitly")
	}
	return project, nil
}

// ForProject returns an independent view for the agent-facing operations.
// The host supplies the binding, never tool arguments or a memory session ID.
func (s *Store) ForProject(name string) *Store {
	project := projectSlug(name)
	return &Store{db: s.db, project: &project}
}

func (s *Store) checkProject(taskType string) error {
	if s.project == nil || (*s.project != "" && *s.project == taskType) {
		return nil
	}
	if *s.project != "" {
		return &ValidationError{
			Field: "task_type", Code: "project_mismatch",
			Message:    "task_type does not match the host project",
			Suggestion: "use task_type=" + *s.project + " for this workspace; do not move other projects' lessons here",
		}
	}
	return &ValidationError{
		Field: "task_type", Code: "project_unbound",
		Message:    "missing or ambiguous host project",
		Suggestion: "configure DROIDS_MEM_PROJECT in the host and restart",
	}
}
