package main

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"github.com/spf13/cobra"
)

func newSkillRulesCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "skill-rules",
		Short: "Review and retrieve project rules for an explicit skill",
		Long: `Run from the directory your agent host opens. FILE is a relative SKILL.md path.
Use full user_rule IDs (droids-mem list --kind user_rule). Starting a review
suspends any earlier judgment until you judge again. Editing the rule or the
skill file requires a new review. Only the last reviewed checkout holds the
approval: reviewing in another worktree withdraws it from the first.
The project comes from the Git checkout; DROIDS_MEM_PROJECT is not used.
refresh is read-only and never claims a project.`,
	}
	for _, spec := range []struct {
		use, help, example string
		count              int
	}{
		{"review FILE ID", "Suspend any prior verdict and issue a single-use review ticket", "review .opencode/skills/audit/SKILL.md mem_...", 2},
		{"judge FILE ID TICKET VERDICT", "Decide the pending review: applicable, not_applicable or unsure", "judge .opencode/skills/audit/SKILL.md mem_... TICKET applicable", 4},
		{"refresh FILE", "Read up to five approved rules without recording usage", "refresh .opencode/skills/audit/SKILL.md", 1},
	} {
		cmd := &cobra.Command{
			Use: spec.use, Short: spec.help, Example: "  droids-mem skill-rules " + spec.example,
			Args: cobra.ExactArgs(spec.count),
			RunE: func(cmd *cobra.Command, args []string) error {
				out, err := runSkillRules(a, cmd, args)
				if err == nil {
					writeBoundedJSON(out, store.MaxContextResponseBytes)
					return nil
				}
				if ve, ok := errors.AsType[*store.ValidationError](err); ok {
					failValidation(ve, "run `droids-mem skill-rules "+cmd.Name()+" --help`")
				}
				_, initErr := errors.AsType[*dbInitError](err)
				_, gateErr := errors.AsType[*db.BootGateError](err)
				switch {
				case initErr || gateErr:
					return err // main owns these envelopes
				case errors.Is(err, store.ErrSkillReview):
					writeError("stale_review", err.Error(), false, withSuggestion("start a new skill-rules review"))
					exitWith(ExitConflict)
				case errors.Is(err, store.ErrProjectBoundElsewhere):
					writeError("project_bound_elsewhere", err.Error(), false,
						withSuggestion("if this checkout replaces that one, run `droids-mem bind --force`"))
					exitWith(ExitConflict)
				case errors.Is(err, sql.ErrNoRows) && cmd.Name() == "review":
					writeError("not_found", "no such user rule in this project", false)
					exitWith(ExitNotFound)
				case errors.Is(err, sql.ErrNoRows):
					writeError("project_unbound", "this checkout has no droids-mem project yet", false,
						withSuggestion("review a rule here first, or run `droids-mem bind`"))
					exitWith(ExitError)
				default:
					writeError("skill_rules_failed", err.Error(), false)
					exitWith(ExitError)
				}
				return nil
			},
		}
		if cmd.Name() == "refresh" {
			// Replace normal auto-remediation with the read-only boot gate.
			cmd.Annotations = map[string]string{bootGateBypass: "true"}
		}
		root.AddCommand(cmd)
	}
	return root
}

func runSkillRules(a *app, cmd *cobra.Command, args []string) (any, error) {
	ctx := cmd.Context()
	name, common, ok := gitWorkspace(ctx, ".")
	if !ok {
		return nil, errors.New("skill rules require a Git checkout")
	}
	ref, err := skillFile(args[0])
	if err != nil {
		return nil, err
	}
	if cmd.Name() == "refresh" {
		if _, err := os.Stat(db.ResolvePath()); errors.Is(err, os.ErrNotExist) {
			return nil, sql.ErrNoRows // nothing saved yet: same as an unbound project
		}
		conn, err := db.OpenReadOnly()
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		s := store.New(conn)
		project, err := s.LookupWorkspace(ctx, name, common)
		if err != nil {
			return nil, err
		}
		return s.ForProject(project).SkillRules(ctx, ref)
	}
	s, err := a.store()
	if err != nil {
		return nil, err
	}
	project, err := s.ResolveWorkspace(ctx, name, common)
	if err != nil {
		return nil, err
	}
	bound := s.ForProject(project)
	if cmd.Name() == "review" {
		return bound.BeginSkillReview(ctx, ref, args[1])
	}
	err = bound.JudgeSkillRule(ctx, ref, args[1], args[2], args[3])
	return map[string]string{"verdict": args[3]}, err
}

func skillFile(path string) (store.SkillRef, error) {
	if !filepath.IsLocal(path) || filepath.Clean(path) != path || filepath.Base(path) != "SKILL.md" {
		return store.SkillRef{}, &store.ValidationError{Field: "file", Retryable: true,
			Message: "expected a clean project-relative SKILL.md path"}
	}
	f, err := os.OpenInRoot(".", path)
	if err != nil {
		return store.SkillRef{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return store.SkillRef{}, err
	}
	if !info.Mode().IsRegular() {
		return store.SkillRef{}, errors.New("skill definition is not a regular file")
	}
	// Include the real source path and modification stamp: a different checkout
	// or a normal edit/revert must not silently inherit the previous approval,
	// while reaching the same checkout through a symlink must.
	source, err := filepath.Abs(path)
	if err == nil {
		source, err = filepath.EvalSymlinks(source)
	}
	if err != nil {
		return store.SkillRef{}, err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q %d\n", source, info.ModTime().UnixNano())
	if _, err = io.Copy(h, f); err != nil {
		return store.SkillRef{}, err
	}
	return store.SkillRef{Path: filepath.ToSlash(path), Revision: fmt.Sprintf("%x", h.Sum(nil))}, nil
}
