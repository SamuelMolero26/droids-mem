package mcpserver

import (
	"context"
	"errors"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/samuelmolero26/droids-mem/internal/state"
	"github.com/samuelmolero26/droids-mem/internal/store"
)

type checkpointArgs struct {
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id"`
	Title     string `json:"title,omitempty"`
	What      string `json:"what,omitempty"`
	Learned   string `json:"learned,omitempty"`
	Decline   bool   `json:"decline,omitempty"`
}

func checkpointToolDef() mcp.Tool {
	return mcp.NewTool("mem_checkpoint",
		mcp.WithDescription("Save the recap requested by the Codex Stop hook, or decline when there is nothing worth recalling."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("Session ID from the Stop hook.")),
		mcp.WithString("turn_id", mcp.Required(), mcp.Description("Turn ID from the Stop hook.")),
		mcp.WithString("title", mcp.Description("One-line recap title.")),
		mcp.WithString("what", mcp.Description("What happened.")),
		mcp.WithString("learned", mcp.Description("What to remember next time.")),
		mcp.WithBoolean("decline", mcp.Description("Set to true to decline instead of saving a recap.")),
	)
}

func checkpointHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, checkpointArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a checkpointArgs) (*mcp.CallToolResult, error) {
		if a.Decline && (a.Title != "" || a.What != "" || a.Learned != "") {
			return toolErr(&store.ValidationError{Field: "decline", Message: "decline cannot be combined with recap text"}), nil
		}
		sessionID := "codex_" + a.SessionID
		if err := store.ValidateSessionID(sessionID); err != nil {
			return toolErr(err), nil
		}
		var saved *store.SaveResponse
		err := state.CompleteCodexCheckpoint(a.SessionID, a.TurnID, st.Project(), func() error {
			if a.Decline {
				return nil
			}
			var err error
			saved, err = st.Save(ctx, store.SaveRequest{
				SessionID: sessionID,
				TaskType:  st.Project(),
				Kind:      "session_summary",
				Title:     a.Title,
				What:      a.What,
				Learned:   a.Learned,
				Origin:    "auto",
			})
			return err
		})
		if errors.Is(err, state.ErrNoCheckpoint) {
			err = &store.ValidationError{Field: "turn_id", Message: err.Error()}
		}
		if err != nil {
			return toolErr(err), nil
		}
		if a.Decline {
			return toolJSON(map[string]string{"status": "declined"})
		}
		saved.MatchedLearned = ""
		return toolJSON(saved)
	}
}
