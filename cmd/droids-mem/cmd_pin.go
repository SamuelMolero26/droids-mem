package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

// newPinCmd and newUnpinCmd are CLI-only: the operator decides what matters
// most, not the agent that wrote the lesson.
func newPinCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "pin [ID]",
		Short: "Keep a user rule in every context, or a session recap for good",
		Long: `A pinned user_rule fills the first of the 5 full rules in mem_context, however
old it is. A pinned session_summary is never deleted automatically.

Each project can pin up to 5 of each. A pin survives edits and moves to the
memory that replaces it. prune skips pinned memories unless you name one with
--id. Without an ID, this lists the pinned memories.`,
		Example: `  droids-mem pin mem_01J9KXVR2E...
  droids-mem pin`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return setPin(a, cmd, args[0], true)
			}
			s, err := a.store()
			if err != nil {
				return err
			}
			pins, err := s.Pins(cmd.Context())
			if err != nil {
				writeError("pin_failed", err.Error(), true)
				exitWith(ExitError)
			}
			writeJSON(map[string]any{"pinned": pins})
			return nil
		},
	}
}

func newUnpinCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "unpin ID",
		Short:   "Remove a pin; the memory itself stays",
		Example: `  droids-mem unpin mem_01J9KXVR2E...`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setPin(a, cmd, args[0], false)
		},
	}
}

func setPin(a *app, cmd *cobra.Command, id string, pinned bool) error {
	s, err := a.store()
	if err != nil {
		return err
	}
	p, err := s.Pin(cmd.Context(), id, pinned)
	if ve, ok := errors.AsType[*store.ValidationError](err); ok {
		if ve.Code == "pin_limit" {
			writeError(ve.Code, ve.Message, false, withField(ve.Field), withSuggestion(ve.Suggestion))
			exitWith(ExitConflict)
		}
		failValidation(ve, "pass a full memory id")
	}
	if err != nil {
		writeError("pin_failed", err.Error(), true)
		exitWith(ExitError)
	}
	if p == nil {
		writeError("not_found", "no memory with id "+id, false, withField("id"),
			withSuggestion("use 'droids-mem list' to find valid IDs"))
		exitWith(ExitNotFound)
	}
	status := "unpinned"
	if pinned {
		status = "pinned"
	}
	writeJSON(struct {
		Status string `json:"status"`
		*store.Pin
	}{status, p})
	return nil
}
