package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var reNotSlug = regexp.MustCompile(`[^a-z0-9._-]+`)

// ProjectSlug turns a checkout or host-supplied name into a task_type. A valid
// name is only lowercased; otherwise each run of other characters becomes one
// "-". It returns "" when nothing usable is left.
func ProjectSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if checkIdentifierForSecrets("task_type", name) != nil {
		return ""
	}
	if !reTaskType.MatchString(name) {
		name = strings.Trim(reNotSlug.ReplaceAllString(name, "-"), "-._")
	}
	if name == "" || len(name) > MaxTaskTypeLen {
		return ""
	}
	return name
}

// hostTaskType accepts the bound project under the name an agent sees on disk,
// so "My App" does not cost a failed call. Anything else is left for
// checkProject to refuse.
func (s *Store) hostTaskType(taskType string) string {
	if s.project != nil && *s.project != "" && ProjectSlug(taskType) == *s.project {
		return *s.project
	}
	return strings.ToLower(strings.TrimSpace(taskType))
}

// ResolveWorkspace returns the project held by one canonical Git common
// directory. The first repository with a name claims it, along with any rows
// saved before binding existed or imported from a shared pool: refusing those
// would lock users out of their own memories. A second same-name repository is
// ambiguous and needs the operator (BindWorkspace). The conditional insert also
// serializes competing first opens.
func (s *Store) ResolveWorkspace(ctx context.Context, name, commonDir string) (string, error) {
	project, err := s.LookupWorkspace(ctx, name, commonDir)
	if errors.Is(err, sql.ErrNoRows) {
		project, _, err = s.BindWorkspace(ctx, name, commonDir, false)
	}
	return project, err
}

// LookupWorkspace checks existing ownership without claiming a new project.
func (s *Store) LookupWorkspace(ctx context.Context, name, commonDir string) (string, error) {
	project := ProjectSlug(name)
	if project == "" || commonDir == "" {
		return "", errors.New("missing or invalid workspace project")
	}
	var owner string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, "project.root."+project).Scan(&owner)
	if err != nil {
		return "", fmt.Errorf("read workspace binding: %w", err)
	}
	if owner != workspaceOwner(commonDir) {
		return "", ErrProjectBoundElsewhere
	}
	return project, nil
}

// ErrProjectBoundElsewhere reports that another repository holds the project.
var ErrProjectBoundElsewhere = errors.New("project is bound to another repository")

// BindWorkspace is the operator's explicit counterpart to ResolveWorkspace. It
// returns the bound project and how many memories that opens. Only force moves
// a project away from another repository.
func (s *Store) BindWorkspace(ctx context.Context, name, commonDir string, force bool) (string, int, error) {
	project := ProjectSlug(name)
	if project == "" || commonDir == "" {
		return "", 0, errors.New("missing or invalid workspace project")
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
		WHERE meta.value = excluded.value OR ?`,
		"project.root."+project, workspaceOwner(commonDir), force)
	if err != nil {
		return "", 0, fmt.Errorf("bind workspace: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", 0, fmt.Errorf("bind workspace: %w", err)
	}
	if n == 0 {
		return project, 0, ErrProjectBoundElsewhere
	}
	var memories int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memories WHERE task_type = ?`, project).Scan(&memories); err != nil {
		return "", 0, fmt.Errorf("count project memories: %w", err)
	}
	return project, memories, nil
}

func workspaceOwner(commonDir string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(commonDir)))
}

// ForProject returns an independent view for the agent-facing operations.
// The host supplies the binding, never tool arguments or a memory session ID.
func (s *Store) ForProject(name string) *Store {
	project := ProjectSlug(name)
	return &Store{db: s.db, project: &project}
}

// Project names the bound project, or "" for an operator or unbound store.
func (s *Store) Project() string {
	if s.project == nil {
		return ""
	}
	return *s.project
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
		Suggestion: "if another repository with this name holds the project, ask the user to run `droids-mem bind --force` here to move it; outside Git, set DROIDS_MEM_PROJECT for this host; then restart the host",
	}
}
