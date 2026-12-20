package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/samuelmolero26/droids-mem/internal/mcpserver"
	"github.com/samuelmolero26/droids-mem/internal/state"
)

func newServeCmd(a *app) *cobra.Command {
	var addr, endpoint string
	var stdio bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP bridge server (Streamable HTTP + bearer auth)",
		Long: `serve starts the droids-mem MCP bridge on the configured address.
It is a LOCAL bridge: the default bind is loopback, and the only supported
consumer is an agent host on this machine. Serving other machines is not a
supported configuration — see future.todo "remote install".

Requires DROIDS_MEM_MCP_TOKEN. Env overrides:
  DROIDS_MEM_MCP_ADDR     (default :7777)
  DROIDS_MEM_MCP_ENDPOINT (default /mcp)
  DROIDS_MEM_PROJECT      project for scoped memory tools (required on HTTP;
                          stdio can infer a new Git workspace)

--stdio serves MCP over stdin/stdout instead, for hosts that spawn the
server as a child process (codex, opencode). No port, token, or
ensure-server; the host owns the lifecycle. --addr/--endpoint are ignored.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.store()
			if err != nil {
				return err
			}
			gm, err := graphManager()
			if err != nil {
				return err
			}
			defer gm.Close()
			if stdio {
				project := workspaceProject(cmd.Context(), s, ".")
				return mcpserver.RunStdio(mcpserver.Config{Graphs: gm, Project: project}, s)
			}
			tok, err := state.LoadOrCreateToken()
			if err != nil {
				return fmt.Errorf("load token: %w", err)
			}
			cfg := mcpserver.Config{
				Addr:     envOr("DROIDS_MEM_MCP_ADDR", addr),
				Endpoint: envOr("DROIDS_MEM_MCP_ENDPOINT", endpoint),
				Token:    tok,
				Project:  os.Getenv("DROIDS_MEM_PROJECT"),
				Graphs:   gm,
				Version:  version,
			}
			return mcpserver.Run(cmd.Context(), cfg, s)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", mcpserver.DefaultAddr, "bind address (env DROIDS_MEM_MCP_ADDR overrides)")
	cmd.Flags().StringVar(&endpoint, "endpoint", mcpserver.DefaultEndpoint, "MCP endpoint path (env DROIDS_MEM_MCP_ENDPOINT overrides)")
	cmd.Flags().BoolVar(&stdio, "stdio", false, "Serve MCP over stdin/stdout (for stdio hosts: codex, opencode)")
	return cmd
}

// envOr returns env value if set, else fallback.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
