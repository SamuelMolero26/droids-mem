package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"github.com/spf13/cobra"
)

// version is the build version, injected via -ldflags "-X main.version=...".
// Defaults to "dev" for local builds.
var version = "dev"

// bootGateBypass marks a command as exempt from db.AssertBootReady. Used by
// the migrate subcommand, which exists precisely to satisfy the gate, and by
// `schema`, which prints the CLI parameter schemas for MCP tooling — it never
// touches the DB or DDL.
const bootGateBypass = "bypass_boot_gate"

// app lazily opens the database on first use so commands that never touch
// data (--help, schema, bare flag errors) leave the filesystem alone — no
// state dir, no DB file, no migrations as a side effect of printing help.
type app struct {
	once sync.Once
	db   *sql.DB
	st   *store.Store
	err  error
}

// store opens the DB on first call and memoizes the result. Safe to call
// from PersistentPreRunE and RunE in any order.
func (a *app) store() (*store.Store, error) {
	a.once.Do(func() {
		a.db, a.err = db.Open()
		if a.err == nil {
			a.st = store.New(a.db)
		}
	})
	if a.err != nil {
		return nil, &dbInitError{a.err}
	}
	return a.st, nil
}

func (a *app) close() {
	if a.db != nil {
		_ = a.db.Close()
	}
}

// dbInitError tags failures from db.Open so main can emit the db_init_failed
// envelope instead of a generic usage error.
type dbInitError struct{ err error }

func (e *dbInitError) Error() string { return e.err.Error() }
func (e *dbInitError) Unwrap() error { return e.err }

func main() {
	a := &app{}
	defer a.close()

	root := &cobra.Command{
		Use:     "droids-mem",
		Version: version,
		Short:   "Persistent memory tool for AI agents",
		Long: `droids-mem gives AI agents a persistent memory layer backed by SQLite + FTS5.

Agents save structured lessons, search past lessons, and load context at the
start of each run — all via a local binary with zero external dependencies.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Annotations[bootGateBypass] == "true" {
				return nil
			}
			s, err := a.store()
			if err != nil {
				return err
			}
			err = db.AssertBootReady(a.db)
			var bgErr *db.BootGateError
			if err == nil || !errors.As(err, &bgErr) {
				return err // ready, or a failure migrating can't fix — surface as-is
			}
			// Auto-remediate rather than take down all memory tools until a
			// manual migrate (issue #29). --rescrub is the only safe unattended
			// mode: it re-runs the scrub patterns, so it can only make data
			// more-scrubbed. --no-rescrub encodes the human judgment "no row
			// holds plaintext" and must never be auto-chosen.
			// Runs for every non-bypassed command, so the first read (list,
			// search, doctor) after an upgrade triggers this one-time rescrub
			// row rewrite; on a large corpus it can outlast ensure-server's 5s
			// /healthz poll, so the spawned serve may briefly report "not
			// healthy" mid-migration. (The tokenizer flip already happened at
			// open — boot ladder rung 7→8, before the gate.)
			// ponytail: concurrent cold-start (hook → ensure-server → serve) can
			// race here; Migrate's BEGIN IMMEDIATE serializes them and losers
			// re-rescrub idempotently. Add coordination only if that waste bites.
			summary, merr := store.Migrate(cmd.Context(), s, true)
			if merr != nil {
				// Fail closed: return the gate error so the manual remediation
				// string still shows; log merr since the gate error omits it.
				log.Printf("boot gate: auto-migration failed: %v", merr)
				return err
			}
			log.Printf("boot gate: auto-rescrubbed stale DB — %d rows rewritten, %d redactions",
				summary.RowsRewritten, summary.TotalRedactions)
			return nil
		},
		// Content-first (AXI §8): a bare `droids-mem` shows live corpus state and
		// next steps, not the usage banner. Subcommands take over as usual.
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.store()
			if err != nil {
				// Runtime failure, not a usage error — don't let it fall through
				// to the cobra usage_error branch (wrong exit code + --help hint).
				writeError("home_failed", err.Error(), true)
				exitWith(ExitError)
			}
			view, err := homeView(cmd.Context(), s)
			if err != nil {
				writeError("home_failed", err.Error(), true)
				exitWith(ExitError)
			}
			writeJSON(view)
			return nil
		},
	}

	root.AddCommand(
		newSaveCmd(a),
		newSearchCmd(a),
		newContextCmd(a),
		newSkillRulesCmd(a),
		newListCmd(a),
		newRecentSessionsCmd(a),
		newSessionCmd(a),
		newInstallCmd(),
		newUninstallCmd(),
		newGetCmd(a),
		newDoctorCmd(a),
		newPruneCmd(a),
		newPinCmd(a),
		newUnpinCmd(a),
		newSchemaCmd(),
		newScrubCmd(),
		newTUICmd(a),
		newUpgradeCmd(),
		newGraphCmd(),
		newStatuslineCmd(),
		newServeCmd(a),
		newEnsureServerCmd(),
		newMigrateCmd(a),
		newBindCmd(a),
	)

	// Signal-aware root context so Ctrl-C reaches cmd.Context() — without it a
	// long `migrate --rescrub` (or the boot gate's auto-rescrub) would run the
	// whole corpus out with no way to stop it. serve derives its own
	// NotifyContext from this one, so its shutdown path is unaffected.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := root.ExecuteContext(ctx); err != nil {
		if initErr, ok := errors.AsType[*dbInitError](err); ok {
			writeError("db_init_failed", initErr.Error(), false,
				withSuggestion("check DROIDS_MEM_DB env var or ensure ~/.droids-mem/ is writable"),
			)
			os.Exit(ExitError)
		}
		if bg, ok := errors.AsType[*db.BootGateError](err); ok {
			writeError("boot_gate", bg.Reason, false,
				withSuggestion(bg.Migration),
			)
			os.Exit(ExitError)
		}
		// Everything reaching here is a cobra usage error (unknown flag, unknown
		// command, missing required flag). Emit the structured envelope instead
		// of raw text so an agent can read the failure (AXI §6).
		writeError("usage_error", err.Error(), false,
			withSuggestion("run `droids-mem <command> --help` for the command's valid flags and arguments"),
		)
		os.Exit(ExitUsage)
	}
}

// exitWith terminates the process with the given exit code.
// Used by command handlers after writing their output.
func exitWith(code int) {
	os.Exit(code)
}
