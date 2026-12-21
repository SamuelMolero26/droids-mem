package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/samuelmolero26/droids-mem/internal/graph"
	"github.com/samuelmolero26/droids-mem/internal/mcpserver"
	"github.com/samuelmolero26/droids-mem/internal/state"
)

// graphTarget resolves a graph subcommand's target from either the positional
// arg or its name-matched flag (--symbol/--package), enforcing exactly one so
// the MCP arg names work on the CLI without a second, conflicting source.
func graphTarget(args []string, flagVal, kind string) (string, error) {
	switch {
	case len(args) == 1 && flagVal != "":
		return "", fmt.Errorf("pass the %s once: as an argument or via --%s, not both", kind, kind)
	case len(args) == 1:
		return args[0], nil
	case flagVal != "":
		return flagVal, nil
	default:
		return "", fmt.Errorf("provide a %s: as an argument (`graph %s <%s>`) or via --%s", kind, kind, kind, kind)
	}
}

// graphCLIWait bounds how long a one-shot CLI query waits for a rebuild it
// triggered. Generous, because the alternative is answering from a graph that
// is known to be out of date.
const graphCLIWait = 60 * time.Second

// freshenForCLI brings the repo's graph up to date before a read query.
//
// The CLI is a one-shot process: it exits the moment the command returns, so an
// async rebuild has nobody to hand its result to and dies unfinished. Without
// this, a stale graph on the CLI path could never refresh — every invocation
// restarted the same build and then killed it. `graph index` is unaffected: it
// already rebuilds synchronously.
//
// Failures are deliberately swallowed. WaitBuild returning an error (or timing
// out) is not fatal here: the query below still serves the last good graph, and
// its freshness line reports the staleness and the index error.
func freshenForCLI(ctx context.Context, gm *graph.Manager, repo string) {
	_, _ = gm.WaitBuild(ctx, repo, graphCLIWait)
}

// graphManager builds the code-graph manager rooted at <state dir>/graphs.
// Shared by `graph` subcommands and `serve` (ADR-0020).
func graphManager() (*graph.Manager, error) {
	dir, err := state.Dir()
	if err != nil {
		return nil, err
	}
	return graph.NewManager(filepath.Join(dir, "graphs")), nil
}

func newGraphCmd() *cobra.Command {
	var repo string
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Query a repo's code graph — Go, Python, TypeScript, JavaScript, Swift",
		Long: `graph indexes a repo's symbols and call edges and answers surgical
code questions without file crawling.

Two tiers, and every response names which one answered it. Go is type-checker
backed (precision: resolved), so interface dispatch is resolved and implements
edges are exact. Python, TypeScript and JavaScript are parsed with tree-sitter
(precision: syntactic) — treat those callers and callees as approximate.

The graph is stored per repo under ~/.droids-mem/graphs/ and rebuilt
automatically when the repo changes.`,
	}
	// The code graph never touches mem.db — no boot gate, no store. Cobra
	// annotations don't inherit, so each leaf carries the bypass itself.
	bypass := map[string]string{bootGateBypass: "true"}
	cmd.PersistentFlags().StringVar(&repo, "repo", "", "repo root (default: current directory)")

	resolveRepo := func() string {
		if repo != "" {
			return repo
		}
		wd, _ := os.Getwd()
		return wd
	}

	indexCmd := &cobra.Command{
		Use:         "index",
		Short:       "Build or refresh the repo's graph",
		Args:        cobra.NoArgs,
		Annotations: bypass,
		RunE: func(cmd *cobra.Command, _ []string) error {
			gm, err := graphManager()
			if err != nil {
				return err
			}
			defer gm.Close()
			state.RecordGraphUse("graph_index")
			resp, err := gm.Index(cmd.Context(), resolveRepo())
			if err != nil {
				// A build/type-check failure is retryable only after the repo is
				// fixed — retrying the identical command burns a full go/packages
				// load for a guaranteed-identical failure. Deliberate, matching
				// the query paths' graph_query_failed (issue #72).
				writeError("graph_index_failed", err.Error(), false)
				exitWith(ExitError)
			}
			writeJSON(resp)
			return nil
		},
	}

	var direction, to, symbolFlag string
	var depth int
	var noSource bool
	symbolCmd := &cobra.Command{
		Use:   "symbol <name>",
		Short: "Show a symbol's source + callers/callees as signature stubs",
		// Accept the target positionally OR via --symbol, so the MCP graph_symbol
		// arg name works verbatim on the CLI (surface parity).
		Args:        cobra.MaximumNArgs(1),
		Annotations: bypass,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := graphTarget(args, symbolFlag, "symbol")
			if err != nil {
				return err
			}
			gm, err := graphManager()
			if err != nil {
				return err
			}
			defer gm.Close()
			state.RecordGraphUse("graph_symbol")
			freshenForCLI(cmd.Context(), gm, resolveRepo())
			resp, err := gm.Symbol(cmd.Context(), graph.SymbolRequest{
				Repo:      resolveRepo(),
				Symbol:    target,
				Direction: direction,
				Depth:     depth,
				To:        to,
				NoSource:  noSource,
			})
			if err != nil {
				writeGraphErr(err)
				return nil
			}
			writeString(graph.RenderSymbol(resp))
			return nil
		},
	}
	symbolCmd.Flags().StringVar(&direction, "direction", "both", "edges to follow: up | down | both")
	symbolCmd.Flags().IntVar(&depth, "depth", 1, "transitive hops (max 5); up + depth>1 = blast radius")
	symbolCmd.Flags().StringVar(&to, "to", "", "target symbol: return the call path instead of neighbors")
	symbolCmd.Flags().BoolVar(&noSource, "no-source", false, "omit the symbol's own source body (signature + callers/callees only)")
	// Always the behavior now; the flag stays so existing scripts keep working.
	symbolCmd.Flags().Bool("no-tests", false, "no effect")
	_ = symbolCmd.Flags().MarkHidden("no-tests")
	symbolCmd.Flags().StringVar(&symbolFlag, "symbol", "", "symbol name (alias for the positional arg; matches MCP graph_symbol)")

	var packageFlag string
	packageCmd := &cobra.Command{
		Use:         "package <path>",
		Short:       "Show package or directory signatures",
		Long:        "Show exported signatures for a package name or suffix. Use . for the repository overview or ./dir for an exact repo-relative directory.",
		Args:        cobra.MaximumNArgs(1),
		Annotations: bypass,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := graphTarget(args, packageFlag, "package")
			if err != nil {
				return err
			}
			gm, err := graphManager()
			if err != nil {
				return err
			}
			defer gm.Close()
			state.RecordGraphUse("graph_package")
			freshenForCLI(cmd.Context(), gm, resolveRepo())
			resp, err := gm.Package(cmd.Context(), graph.PackageRequest{
				Repo:    resolveRepo(),
				Package: target,
			})
			if err != nil {
				writeGraphErr(err)
				return nil
			}
			writeString(graph.RenderPackage(resp))
			return nil
		},
	}
	packageCmd.Flags().StringVar(&packageFlag, "package", "", "package path (alias for the positional arg; matches MCP graph_package)")

	var noOpen bool
	uiCmd := &cobra.Command{
		Use:   "ui",
		Short: "Open the graph viewer for this repo in the browser",
		Long: `ui builds (or refreshes) the repo's graph, makes sure the local daemon is
running, and opens the viewer in the default browser. The URL carries a signed
key valid for 12 hours, so it is printed (as JSON "url") only when the browser
could not be opened or --no-open is passed.

If the build fails but an earlier graph exists, the viewer opens on that graph
marked stale, and the build error is printed as index_error.`,
		Args:        cobra.NoArgs,
		Annotations: bypass,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := graph.RepoRoot(resolveRepo())
			if err != nil {
				writeGraphErr(err)
				return nil
			}
			gm, err := graphManager()
			if err != nil {
				return err
			}
			defer gm.Close()
			var indexErr string
			if _, err := gm.Index(cmd.Context(), root); err != nil {
				// Keep going on the last good graph; with none, there is nothing to show.
				if _, perr := gm.PackageOverview(cmd.Context(), root); perr != nil {
					writeError("graph_index_failed", err.Error(), false)
					exitWith(ExitError)
				}
				indexErr = err.Error()
			}

			addr := envOr("DROIDS_MEM_MCP_ADDR", mcpserver.DefaultAddr)
			if !mcpserver.IsLoopbackAddr(addr) {
				writeError("ui_unavailable", fmt.Sprintf("the viewer is served only on a loopback address; DROIDS_MEM_MCP_ADDR=%s is not", addr), false)
				exitWith(ExitError)
			}
			self, err := os.Executable()
			if err != nil {
				return err
			}
			if out, err := exec.CommandContext(cmd.Context(), self, "ensure-server").CombinedOutput(); err != nil { // #nosec G204 -- our own executable, fixed argument
				writeError("ui_server_failed", fmt.Sprintf("ensure-server: %v: %s", err, out), true)
				exitWith(ExitError)
			}
			tok, err := state.LoadOrCreateToken()
			if err != nil {
				return fmt.Errorf("load token: %w", err)
			}
			// The key rides in the URL fragment, which browsers never send to a server.
			u := baseURL(addr) + "/ui/#k=" + mcpserver.UIKey(tok, root, time.Now().Add(mcpserver.UIKeyTTL))
			out := map[string]string{"status": "ok", "repo": root}
			// The URL is a replayable credential: keep it out of stdout (logs,
			// agent transcripts) unless the user has to open it by hand.
			if noOpen || openBrowser(u) != nil {
				out["url"] = u
			}
			if indexErr != "" {
				out["index_error"] = indexErr
			}
			writeJSON(out)
			return nil
		},
	}

	uiCmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open a browser; print the URL instead")

	cmd.AddCommand(indexCmd, symbolCmd, packageCmd, uiCmd)
	return cmd
}

// openBrowser asks the OS to open u and reports whether the opener could be
// started. It never waits on the opener (some xdg-open setups run the browser
// in the foreground), so a late failure is not detected.
func openBrowser(u string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	c := exec.Command(opener, u) // #nosec G204 -- fixed opener, URL is a single argv element, no shell
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait() //nolint:errcheck // reap the child; its exit status is deliberately ignored
	return nil
}

// writeGraphErr emits the error envelope and exits (3 for misses, 1 otherwise).
func writeGraphErr(err error) {
	if errors.Is(err, graph.ErrNotFound) {
		writeError("not_found", err.Error(), true,
			withSuggestion("check spelling, or run `graph package <pkg>` to list symbols"))
		exitWith(ExitNotFound)
	}
	if errors.Is(err, graph.ErrInvalidArgument) {
		writeError("invalid_argument", err.Error(), false)
		exitWith(ExitUsage)
	}
	writeError("graph_query_failed", err.Error(), false)
	exitWith(ExitError)
}
