package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/samuelmolero26/droids-mem/internal/graph"
	"github.com/samuelmolero26/droids-mem/internal/state"
)

// registerGraphTools exposes the native code-graph subsystem (ADR-0020) as
// two MCP tools mirroring the two shapes of real code questions: symbol-
// anchored and scope-anchored. Both are signatures-first: neighbors come back
// as one-line stubs, bodies only for the symbol asked about by exact name.
func registerGraphTools(s *server.MCPServer, gm *graph.Manager) {
	s.AddTool(graphSymbolToolDef(), mcp.NewTypedToolHandler(graphSymbolHandler(gm)))
	s.AddTool(graphPackageToolDef(), mcp.NewTypedToolHandler(graphPackageHandler(gm)))
	s.AddTool(graphBuildWaitToolDef(), mcp.NewTypedToolHandler(graphBuildWaitHandler(gm)))
}

// ---------- graph_symbol ----------

type graphSymbolArgs struct {
	Repo      string  `json:"repo"`
	Symbol    string  `json:"symbol"`
	Direction string  `json:"direction,omitempty"`
	Depth     float64 `json:"depth,omitempty"`
	NoSource  bool    `json:"no_source,omitempty"`
	NoTests   bool    `json:"no_tests,omitempty"`
	To        string  `json:"to,omitempty"`
}

func graphSymbolToolDef() mcp.Tool {
	return mcp.NewTool("graph_symbol",
		mcp.WithDescription("One symbol's source, callers and callees in Go or Python/TS/JS/Swift (heuristic); use instead of grep. A task phrase returns matching qnames. Before editing: direction=up depth=3; if transitive_callers > 10, keep compatibility."),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Absolute project root.")),
		mcp.WithString("symbol", mcp.Required(),
			mcp.Description("'Save', 'Store.Save', a qname, or a task phrase.")),
		mcp.WithString("direction",
			mcp.Description("up = callers, down = callees."),
			mcp.Enum("up", "down", "both"),
		),
		mcp.WithInteger("depth",
			mcp.Description("Hops (default 1)."),
			mcp.DefaultNumber(1), mcp.Min(1), mcp.Max(5),
		),
		mcp.WithString("to",
			mcp.Description("Return the call path to this symbol.")),
		mcp.WithBoolean("no_source",
			mcp.Description("Omit the source body.")),
		mcp.WithBoolean("no_tests",
			mcp.Description("Drop test callers.")),
	)
}

func graphSymbolHandler(gm *graph.Manager) func(context.Context, mcp.CallToolRequest, graphSymbolArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a graphSymbolArgs) (*mcp.CallToolResult, error) {
		state.RecordGraphUse("graph_symbol")
		resp, err := gm.Symbol(ctx, graph.SymbolRequest{
			Repo:      a.Repo,
			Symbol:    a.Symbol,
			Direction: a.Direction,
			Depth:     int(a.Depth),
			To:        a.To,
			NoSource:  a.NoSource,
			NoTests:   a.NoTests,
		})
		if err != nil {
			return graphToolErr(err), nil
		}
		return mcp.NewToolResultText(graph.RenderSymbol(resp)), nil
	}
}

// ---------- graph_package ----------

type graphPackageArgs struct {
	Repo    string `json:"repo"`
	Package string `json:"package"`
}

func graphPackageToolDef() mcp.Tool {
	return mcp.NewTool("graph_package",
		mcp.WithDescription("Exported signatures of a package or directory. '.' is the repo overview."),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Absolute project root.")),
		mcp.WithString("package", mcp.Required(),
			mcp.Description("'.', './dir', or a package name.")),
	)
}

func graphPackageHandler(gm *graph.Manager) func(context.Context, mcp.CallToolRequest, graphPackageArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a graphPackageArgs) (*mcp.CallToolResult, error) {
		state.RecordGraphUse("graph_package")
		resp, err := gm.Package(ctx, graph.PackageRequest{Repo: a.Repo, Package: a.Package})
		if err != nil {
			return graphToolErr(err), nil
		}
		return mcp.NewToolResultText(graph.RenderPackage(resp)), nil
	}
}

// ---------- graph_build_wait ----------

// Bounds for graph_build_wait, mirrored in the tool schema below.
const (
	defaultBuildWait = 30 * time.Second
	maxBuildWait     = 60 * time.Second
)

type graphBuildWaitArgs struct {
	Repo    string  `json:"repo"`
	Timeout float64 `json:"timeout,omitempty"` // seconds, default 30
}

func graphBuildWaitToolDef() mcp.Tool {
	return mcp.NewTool("graph_build_wait",
		mcp.WithDescription("Wait for the graph rebuild after a result says changed: true. completed: false means timeout."),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Absolute project root.")),
		mcp.WithInteger("timeout",
			mcp.Description("Seconds (default 30)."),
			mcp.DefaultNumber(30), mcp.Min(1), mcp.Max(60),
		),
	)
}

func graphBuildWaitHandler(gm *graph.Manager) func(context.Context, mcp.CallToolRequest, graphBuildWaitArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a graphBuildWaitArgs) (*mcp.CallToolResult, error) {
		state.RecordGraphUse("graph_build_wait")
		// Clamp server-side: mcp.Min/Max above is schema advice to the client,
		// not a guarantee, so a client that ignores it must not pin a build slot
		// for an unbounded wait. Depth on graph_symbol is clamped the same way.
		timeout := time.Duration(a.Timeout) * time.Second
		if a.Timeout <= 0 {
			timeout = defaultBuildWait
		}
		timeout = min(timeout, maxBuildWait)
		resp, err := gm.WaitBuild(ctx, a.Repo, timeout)
		if err != nil {
			return graphToolErr(err), nil
		}
		// JSON for structured consumption — small payload, not a TOON table
		b, err := json.Marshal(resp)
		if err != nil {
			return mcp.NewToolResultError("marshal: " + err.Error()), nil //nolint:nilerr // MCP convention: error in result text, not Go return
		}
		return mcp.NewToolResultText(string(b)), nil
	}
}

// graphToolErr keeps not-found errors structured so the agent can distinguish
// a miss (retry with a different name) from a runtime failure.
func graphToolErr(err error) *mcp.CallToolResult {
	if errors.Is(err, graph.ErrNotFound) {
		return mcp.NewToolResultError(fmt.Sprintf(`{"status":"error","error":"not_found","message":%q,"retryable":true,"suggestion":"check spelling, or query graph_package first to list symbols"}`, err.Error()))
	}
	if errors.Is(err, graph.ErrInvalidArgument) {
		return mcp.NewToolResultError(fmt.Sprintf(`{"status":"error","error":"invalid_argument","message":%q,"retryable":false,"suggestion":"provide a valid repo and package"}`, err.Error()))
	}
	return mcp.NewToolResultError(err.Error())
}
