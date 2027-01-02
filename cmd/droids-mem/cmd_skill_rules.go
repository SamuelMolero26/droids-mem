package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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
skill file requires a new review; restoring the exact skill text restores the
approval. Worktrees with the same skill text share it. If their texts differ,
only the last one reviewed holds it.
A skill's approved rules share 160 bytes, because the agent pays for them on
every use. Approve a long rule with judge --text and only its instruction; an
approval that does not fit is refused.
The project comes from the Git checkout; DROIDS_MEM_PROJECT is not used.
refresh and inject are read-only and never claim a project.`,
	}
	for _, spec := range []struct {
		use, help, example string
		count              int
	}{
		{"review FILE ID", "Suspend any prior verdict and issue a single-use review ticket", "review .opencode/skills/audit/SKILL.md mem_...", 2},
		{"judge FILE ID TICKET VERDICT", "Decide the pending review: applicable, not_applicable or unsure", `judge .opencode/skills/audit/SKILL.md mem_... TICKET applicable --text "Use real fixtures."`, 4},
		{"refresh FILE", "Read the approved rules without recording usage", "refresh .opencode/skills/audit/SKILL.md", 1},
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
					writeError("not_found", "no such user rule in this project", false,
						withSuggestion("use the full ID from `droids-mem list --kind user_rule`"))
					exitWith(ExitNotFound)
				case errors.Is(err, sql.ErrNoRows):
					writeError("project_unbound", "this checkout has no droids-mem project yet", false,
						withSuggestion("review a rule here first, or run `droids-mem bind`"))
					exitWith(ExitError)
				case errors.Is(err, os.ErrNotExist):
					writeError("not_found", "no such skill file: "+args[0], false)
					exitWith(ExitNotFound)
				default:
					writeError("skill_rules_failed", err.Error(), false)
					exitWith(ExitError)
				}
				return nil
			},
		}
		if cmd.Name() == "judge" {
			cmd.Flags().String("text", "", "what the agent sees instead of the whole rule: only the instruction")
		}
		if cmd.Name() == "refresh" {
			// Replace normal auto-remediation with the read-only boot gate.
			cmd.Annotations = map[string]string{bootGateBypass: "true"}
		}
		root.AddCommand(cmd)
	}
	root.AddCommand(newSkillInjectCmd())
	return root
}

// newSkillInjectCmd prints rules as text for a host that runs commands written
// in SKILL.md. It always exits 0: Claude Code drops the whole skill otherwise.
func newSkillInjectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inject DIR",
		Short: "Print the approved rules as text, for a command inside SKILL.md",
		Long: `Prints the rules approved for DIR/SKILL.md, or nothing when it has none.
Diagnostics go to stderr. Runs from any directory and exits 0 even when the
lookup fails. For Claude Code, add to SKILL.md:

  allowed-tools: Bash(droids-mem skill-rules inject *)     (in the frontmatter)
  !` + "`" + `droids-mem skill-rules inject "${CLAUDE_SKILL_DIR}" 2>/dev/null || true` + "`" + `     (in the body)

Without the allowed-tools line Claude Code refuses to load the skill.`,
		Example:     `  droids-mem skill-rules inject .claude/skills/audit`,
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{bootGateBypass: "true"},
		Run: func(cmd *cobra.Command, args []string) {
			var bundle *store.SkillBundle
			err := os.Chdir(args[0])
			if err == nil {
				bundle, err = readSkillRules(cmd.Context(), "SKILL.md")
			}
			if errors.Is(err, sql.ErrNoRows) {
				return // no rules were ever saved here
			}
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "droids-mem: skill rules unavailable: %v\n", err)
				return
			}
			fmt.Fprint(cmd.OutOrStdout(), bundle.PromptText())
			if bundle.NeedsReviewTotal > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "droids-mem: rules needing review: %d; run skill-rules refresh for details\n", bundle.NeedsReviewTotal)
			}
		},
	}
}

func runSkillRules(a *app, cmd *cobra.Command, args []string) (any, error) {
	ctx := cmd.Context()
	if cmd.Name() == "refresh" {
		return readSkillRules(ctx, args[0])
	}
	name, common, ref, err := locateSkill(ctx, args[0])
	if err != nil {
		return nil, err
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
	text, err := cmd.Flags().GetString("text")
	if err != nil {
		return nil, err
	}
	err = bound.JudgeSkillRule(ctx, ref, args[1], args[2], args[3], text)
	return map[string]string{"verdict": args[3]}, err
}

// readSkillRules never creates a database or claims a project.
func readSkillRules(ctx context.Context, file string) (*store.SkillBundle, error) {
	name, common, ref, err := locateSkill(ctx, file)
	if err != nil {
		return nil, err
	}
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

// locateSkill returns the checkout's identity and the skill's stored reference.
func locateSkill(ctx context.Context, file string) (name, common string, ref store.SkillRef, err error) {
	name, common, ok := gitWorkspace(ctx, ".")
	if !ok {
		return "", "", ref, errors.New("skill rules require a Git checkout")
	}
	if ref, err = skillFile(file); err != nil {
		return "", "", ref, err
	}
	// Store the path from the checkout root: two packages can each have a skill
	// at the same path below them.
	prefix, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-prefix").Output()
	if err != nil {
		return "", "", ref, fmt.Errorf("locate skill in checkout: %w", err)
	}
	ref.Path = strings.TrimSuffix(string(prefix), "\n") + ref.Path
	return name, common, ref, nil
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
	// Content only: Git rewrites modification times on every branch switch.
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return store.SkillRef{}, err
	}
	return store.SkillRef{Path: filepath.ToSlash(path), Revision: fmt.Sprintf("%x", h.Sum(nil))}, nil
}
