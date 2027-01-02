package mcpserver

import (
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// Hosts ask the user before a tool that may change something. Undeclared, every
// tool counts as one, and Codex cancels even a search when it cannot ask.
func TestTools_DeclareWhetherTheyWrite(t *testing.T) {
	for readOnly, tools := range map[bool][]mcp.Tool{
		true: {searchToolDef(), contextToolDef(), getToolDef(), corpusToolDef(),
			graphSymbolToolDef(), graphPackageToolDef(), graphBuildWaitToolDef()},
		false: {saveToolDef(), judgeToolDef(), checkpointToolDef()},
	} {
		for _, tool := range tools {
			if got := tool.Annotations.ReadOnlyHint; got == nil || *got != readOnly {
				t.Errorf("%s: read-only = %v, want %t", tool.Name, got, readOnly)
			}
		}
	}
}
