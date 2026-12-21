package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// newBindCmd shows this repository's binding and, with --force, moves the
// project here from a same-name repository. Hosts bind on first open, so this
// is only for resolving a collision. CLI-only: an agent must not grant itself
// access.
func newBindCmd(a *app) *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "bind",
		Short: "Show or take over the project bound to this Git repository",
		Long: `Agent hosts bind a repository to the project named after its main checkout the
first time they run there, including memories that already exist. Linked
worktrees share the binding.

Use this command to check the binding, or --force to take the project over from
another repository with the same name. Restart the agent host afterwards.`,
		Example: `  droids-mem bind
  droids-mem bind --force   # after moving the checkout`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.store()
			if err != nil {
				return err
			}
			name, common, ok := gitWorkspace(cmd.Context(), ".")
			if !ok {
				writeError("not_a_repository", "the current directory is not in a Git checkout", false,
					withSuggestion("run it inside the repository, or set DROIDS_MEM_PROJECT for a non-Git workspace"))
				exitWith(ExitUsage)
			}
			project, memories, err := s.BindWorkspace(cmd.Context(), name, common, force)
			if errors.Is(err, store.ErrProjectBoundElsewhere) {
				writeError("project_bound_elsewhere", err.Error(), false, withInput(project),
					withSuggestion("if this checkout replaces that one, run `droids-mem bind --force`; otherwise set a different DROIDS_MEM_PROJECT for this host"))
				exitWith(ExitConflict)
			}
			if err != nil {
				writeError("bind_failed", err.Error(), false, withInput(name),
					withSuggestion("set DROIDS_MEM_PROJECT if the checkout name is not a valid project slug"))
				exitWith(ExitError)
			}
			writeJSON(map[string]any{"status": "bound", "project": project, "memories": memories})
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Take the project over from another repository")

	return cmd
}
