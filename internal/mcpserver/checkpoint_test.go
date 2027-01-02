package mcpserver

import (
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// Neither call can ever succeed, so the agent must not be told to retry it.
func TestCheckpoint_HopelessCallsAreNotRetryable(t *testing.T) {
	t.Setenv("DROIDS_MEM_HOME", t.TempDir())
	handler := checkpointHandler(newTestStore(t).ForProject("handlertest"))
	for name, args := range map[string]checkpointArgs{
		"nothing requested":  {SessionID: "s", TurnID: "t", Decline: true},
		"decline with recap": {SessionID: "s", TurnID: "t", Decline: true, Title: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := handler(t.Context(), mcp.CallToolRequest{}, args)
			if err != nil {
				t.Fatal(err)
			}
			if got := errText(t, res); !strings.Contains(got, `"retryable":false`) {
				t.Errorf("error = %s, want one that is not retryable", got)
			}
		})
	}
}
