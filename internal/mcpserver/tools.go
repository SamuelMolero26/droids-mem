package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/oklog/ulid/v2"
	"github.com/samuelmolero26/droids-mem/internal/scrub"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func registerTools(s *server.MCPServer, st *store.Store) {
	s.AddTool(saveToolDef(), mcp.NewTypedToolHandler(saveHandler(st)))
	s.AddTool(searchToolDef(), mcp.NewTypedToolHandler(searchHandler(st)))
	s.AddTool(contextToolDef(), mcp.NewTypedToolHandler(contextHandler(st)))
	s.AddTool(getToolDef(), mcp.NewTypedToolHandler(getHandler(st)))
	s.AddTool(corpusToolDef(), mcp.NewTypedToolHandler(corpusHandler(st)))
	s.AddTool(judgeToolDef(), mcp.NewTypedToolHandler(judgeHandler(st)))
}

// ---------- mem_judge ----------

func judgeToolDef() mcp.Tool {
	return mcp.NewTool("mem_judge",
		mcp.WithDescription("Record how two lessons of the same kind relate. mem_get both before supersedes."),
		mcp.WithString("id", mcp.Required(),
			mcp.Description("For supersedes, the one that stays.")),
		mcp.WithString("other_id", mcp.Required(),
			mcp.Description("The other lesson.")),
		mcp.WithString("verdict", mcp.Required(),
			mcp.Description("supersedes deletes other_id; conflicts keeps both, flagged."),
			mcp.Enum("compatible", "conflicts", "supersedes", "unsure")),
		mcp.WithBoolean("confirmed",
			mcp.Description("Required for supersedes. Ask the user first for rules and architecture.")),
	)
}

func judgeHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, store.JudgeRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a store.JudgeRequest) (*mcp.CallToolResult, error) {
		resp, err := st.Judge(ctx, a)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(resp)
	}
}

// ---------- mem_save ----------

type saveArgs struct {
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	What       string `json:"what"`
	Learned    string `json:"learned"`
	TaskType   string `json:"task_type"`
	Tags       string `json:"tags,omitempty"`
	Scope      string `json:"scope,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Force      bool   `json:"force,omitempty"`
	Supersedes string `json:"supersedes,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
}

func saveToolDef() mcp.Tool {
	return mcp.NewTool("mem_save",
		mcp.WithDescription("Save a reusable lesson, unprompted: a fix, an approach, a user correction. Max 6144 bytes in all. Judge each returned 'related' lesson with mem_judge before replying; if you cannot tell which holds, record conflicts, then ask the user."),
		mcp.WithString("kind", mcp.Required(),
			mcp.Description("Memory kind."),
			mcp.Enum("error_resolution", "task_pattern", "user_rule", "session_summary"),
		),
		mcp.WithString("title", mcp.Required(),
			mcp.Description("One-line summary.")),
		mcp.WithString("what", mcp.Required(),
			mcp.Description("What happened.")),
		mcp.WithString("learned", mcp.Required(),
			mcp.Description("What to do next time.")),
		mcp.WithString("task_type", mcp.Required(),
			mcp.Description("Project slug: the repo name.")),
		mcp.WithString("tags",
			mcp.Description("Space-separated. Never secrets.")),
		mcp.WithString("scope",
			mcp.Description("'personal' (default) or 'shared' (enters the share pool)."),
			mcp.Enum("personal", "shared"),
		),
		mcp.WithString("session_id",
			mcp.Description("From mem_context.")),
		mcp.WithBoolean("force",
			mcp.Description("Overwrite an exact duplicate.")),
		mcp.WithString("supersedes",
			mcp.Description("Id this replaces and deletes; same kind and scope.")),
		mcp.WithBoolean("dry_run",
			mcp.Description("Preview without writing.")),
	)
}

func saveHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, saveArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a saveArgs) (*mcp.CallToolResult, error) {
		resp, err := st.Save(ctx, store.SaveRequest{
			SessionID:  a.SessionID,
			TaskType:   a.TaskType,
			Kind:       a.Kind,
			Title:      a.Title,
			What:       a.What,
			Learned:    a.Learned,
			Tags:       a.Tags,
			Scope:      a.Scope,
			Force:      a.Force,
			Supersedes: a.Supersedes,
			DryRun:     a.DryRun,
		})
		if err != nil {
			return toolErr(err), nil
		}
		if a.DryRun {
			// Store rolled the txn back — resp.ID is a phantom. Mirror the CLI's
			// dry_run envelope so the agent never mistakes a preview for a write.
			return toolJSON(map[string]any{
				"status":     "dry_run",
				"would":      resp.Status,
				"matched_id": resp.MatchedID,
				"reason":     resp.Reason,
				"related":    resp.Related,
				"session_id": resp.SessionID,
			})
		}
		// The agent just sent this body; matched_id is enough to fetch ours.
		resp.MatchedLearned = ""
		return toolJSON(resp)
	}
}

// ---------- mem_search ----------

type searchArgs struct {
	Query       string  `json:"query"`
	TaskType    string  `json:"task_type,omitempty"`
	Kind        string  `json:"kind,omitempty"`
	Limit       float64 `json:"limit,omitempty"`
	AllProjects bool    `json:"all_projects,omitempty"`
}

func searchToolDef() mcp.Tool {
	return mcp.NewTool("mem_search",
		mcp.WithDescription("Search lessons mid-run, on a topic shift or a gap. Returns previews; mem_get an id for the body. authored_at is unix seconds: verify old lessons."),
		mcp.WithString("query", mcp.Required(),
			mcp.Description("Search phrase.")),
		mcp.WithString("task_type",
			mcp.Description("Bound project only.")),
		mcp.WithString("kind",
			mcp.Description("Kind filter."),
			mcp.Enum("error_resolution", "task_pattern", "user_rule", "session_summary"),
		),
		mcp.WithInteger("limit",
			mcp.Description("Default 5, max 20."),
			mcp.DefaultNumber(5), mcp.Min(1), mcp.Max(20),
		),
		mcp.WithBoolean("all_projects",
			mcp.Description("Search every project; mem_get opens only the bound one's results.")),
	)
}

func searchHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, searchArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a searchArgs) (*mcp.CallToolResult, error) {
		resp, err := st.Search(ctx, store.SearchRequest{
			Query:       a.Query,
			TaskType:    a.TaskType,
			Kind:        a.Kind,
			Limit:       int(a.Limit),
			AllProjects: a.AllProjects,
		})
		if err != nil {
			return toolErr(err), nil
		}
		help := "Call mem_get with a result id to read the full body"
		if a.AllProjects {
			help = "mem_get opens only the bound project's results"
		}
		return toolJSON(store.ToCompactSearchResponse(resp, help))
	}
}

// ---------- mem_context ----------

type contextArgs struct {
	TaskType  string `json:"task_type"`
	Query     string `json:"query,omitempty"`
	Mode      string `json:"mode,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// contextEnvelope augments store.ContextResponse with the session_id the agent
// should thread through subsequent mem_save calls in this Run. See ADR 0003 —
// hybrid agent-owned session ownership.
type contextEnvelope struct {
	SessionID string                 `json:"session_id"`
	Context   *store.ContextResponse `json:"context"`
}

func contextToolDef() mcp.Tool {
	return mcp.NewTool("mem_context",
		mcp.WithDescription("Call first, with a short task query. Returns lessons and a session_id for mem_save. mem_get expands stubs."),
		mcp.WithString("task_type", mcp.Required(),
			mcp.Description("Project slug: the repo name.")),
		mcp.WithString("query",
			mcp.Description("Ranks by relevance; empty ranks by recency.")),
		mcp.WithString("mode",
			mcp.Description("orient (default), deep (more bodies), refresh (rules and last session).")),
		mcp.WithString("session_id",
			mcp.Description("Reuse after the first call.")),
	)
}

func contextHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, contextArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a contextArgs) (*mcp.CallToolResult, error) {
		if err := store.ValidateSessionID(a.SessionID); err != nil {
			return toolErr(err), nil
		}
		resp, err := st.Context(ctx, store.ContextRequest{
			TaskType: a.TaskType,
			Query:    a.Query,
			Mode:     store.ContextMode(a.Mode),
		})
		if err != nil {
			return toolErr(err), nil
		}
		sid := a.SessionID
		if sid == "" {
			sid = "sess_" + ulid.Make().String()
		}
		if resp.StubbedCount > 0 {
			resp.Help = []string{"Call mem_get with a returned stub id to read the full body"}
		}
		if resp.OmittedCount > 0 {
			resp.Help = append(resp.Help, "Call mem_search for omitted memories, then mem_get with a result id")
		}
		trim := func(m *store.ContextMemory) {
			m.Tier, m.CreatedAt, m.ExpandCount, m.LastExpandedAt = "", 0, 0, 0
		}
		if resp.LastSession != nil {
			trim(resp.LastSession)
		}
		for i := range resp.UserRules {
			trim(&resp.UserRules[i])
		}
		for i := range resp.Browse {
			trim(&resp.Browse[i])
		}
		return toolJSONBounded(
			contextEnvelope{SessionID: sid, Context: resp},
			store.MaxContextResponseBytes,
		)
	}
}

// ---------- mem_get ----------

type getArgs struct {
	ID string `json:"id"`
}

func getToolDef() mcp.Tool {
	return mcp.NewTool("mem_get",
		mcp.WithDescription("Fetch one lesson in full."),
		mcp.WithString("id", mcp.Required(),
			mcp.Description("Memory id.")),
	)
}

func getHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, getArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a getArgs) (*mcp.CallToolResult, error) {
		m, err := st.Get(ctx, a.ID)
		if err != nil {
			return toolErr(err), nil
		}
		if m == nil {
			return mcp.NewToolResultError(fmt.Sprintf("memory %q not found in the bound project", a.ID)), nil
		}
		// Telemetry and dedupe internals cost tokens and inform nothing.
		m.Fingerprint, m.SessionID, m.CreatedAt, m.UpdatedAt, m.ExpandCount, m.LastExpandedAt = "", "", 0, 0, 0, 0
		return toolJSON(m)
	}
}

// ---------- mem_corpus ----------

type corpusArgs struct {
	Limit float64 `json:"limit,omitempty"`
}

// RecentSessionStub is a lightweight summary of one session_summary memory
// for the mem_corpus response. Origin names how the row was authored
// ("manual" for explicit saves, "auto" for the session-end path) so the
// agent can tell its own recaps apart from automatic ones.
type RecentSessionStub struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"created_at"`
	Origin    string `json:"origin,omitempty"`
}

type corpusResponse struct {
	TaskTypes      []store.TaskTypeCount `json:"task_types"`
	ByKind         map[string]int        `json:"by_kind"`
	Total          int                   `json:"total"`
	RecentSessions []RecentSessionStub   `json:"recent_sessions,omitempty"`
	Help           []string              `json:"help,omitempty"`
}

func corpusToolDef() mcp.Tool {
	return mcp.NewTool("mem_corpus",
		mcp.WithDescription("Counts by task_type and kind, plus this project's recent sessions; mem_get an id. Only if unsure of the task_type."),
		mcp.WithInteger("limit",
			mcp.Description("Default 5, max 20."),
			mcp.DefaultNumber(5), mcp.Min(1), mcp.Max(20),
		),
	)
}

func corpusHandler(st *store.Store) func(context.Context, mcp.CallToolRequest, corpusArgs) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, _ mcp.CallToolRequest, a corpusArgs) (*mcp.CallToolResult, error) {
		limit := int(a.Limit)
		if limit <= 0 {
			limit = 5
		}
		if limit > 20 {
			limit = 20
		}

		// Gather corpus data from multiple store methods.
		counts, err := st.Counts(ctx)
		if err != nil {
			return toolErr(err), nil
		}

		types, err := st.ListTaskTypes(ctx)
		if err != nil {
			return toolErr(err), nil
		}

		// Without a bound project the counts still help; the recaps cannot be
		// listed, so say why instead of returning none.
		var help []string
		sessions, err := st.RecentSummaries(ctx, limit)
		if ve, ok := errors.AsType[*store.ValidationError](err); ok {
			sessions, help = &store.RecentSessionsResponse{}, []string{"recent_sessions needs a bound project: " + ve.Suggestion}
		} else if err != nil {
			return toolErr(err), nil
		}

		// recent_sessions already carries the titles.
		for i := range types {
			types[i].LatestSession = ""
		}

		stubs := make([]RecentSessionStub, 0, len(sessions.Sessions))
		for _, s := range sessions.Sessions {
			stubs = append(stubs, RecentSessionStub{ID: s.ID, Title: s.Title, CreatedAt: s.CreatedAt, Origin: s.Origin})
		}

		resp := corpusResponse{
			TaskTypes:      types,
			ByKind:         counts.ByKind,
			Total:          counts.Total,
			RecentSessions: stubs,
			Help:           help,
		}
		return toolJSON(resp)
	}
}

// ---------- helpers ----------

func toolJSON(v any) (*mcp.CallToolResult, error) {
	return toolJSONBounded(v, math.MaxInt)
}

func toolJSONBounded(v any, maxBytes int) (*mcp.CallToolResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal response: %w", err)
	}
	if len(b) > maxBytes {
		return toolErr(fmt.Errorf("encoded response exceeds %d-byte transport budget", maxBytes)), nil
	}
	return mcp.NewToolResultText(string(b)), nil
}

// toolErr wraps store errors (validation + runtime) as MCP tool errors so the
// agent receives a structured failure instead of a transport-level exception.
// ValidationError fields are marshaled into a single JSON envelope so the
// agent sees code/field/message/retryable/suggestion + optional metadata
// (offending_tags, matched_patterns, scrub) without parsing prose.
func toolErr(err error) *mcp.CallToolResult {
	if ve, ok := errors.AsType[*store.ValidationError](err); ok {
		payload := struct {
			Status          string             `json:"status"`
			Error           string             `json:"error"`
			Code            string             `json:"code,omitempty"`
			Field           string             `json:"field,omitempty"`
			Message         string             `json:"message"`
			Retryable       bool               `json:"retryable"`
			Suggestion      string             `json:"suggestion,omitempty"`
			Limit           int                `json:"limit,omitempty"`
			Actual          int                `json:"actual,omitempty"`
			OffendingTags   []string           `json:"offending_tags,omitempty"`
			MatchedPatterns []string           `json:"matched_patterns,omitempty"`
			Scrub           *scrub.ScrubReport `json:"scrub,omitempty"`
		}{
			Status:          "error",
			Error:           "validation_error",
			Code:            ve.Code,
			Field:           ve.Field,
			Message:         ve.Message,
			Retryable:       ve.Retryable,
			Suggestion:      ve.Suggestion,
			Limit:           ve.Limit,
			Actual:          ve.Actual,
			OffendingTags:   ve.OffendingTags,
			MatchedPatterns: ve.MatchedPatterns,
			Scrub:           ve.Scrub,
		}
		b, merr := json.Marshal(payload)
		if merr != nil {
			// Scrub carries float rates; an unencodable one must not cost the
			// agent the reason its save was rejected.
			return mcp.NewToolResultError(ve.Message)
		}
		return mcp.NewToolResultError(string(b))
	}
	// Runtime errors (dominant case: BEGIN IMMEDIATE write-lock timeout under
	// concurrent writers, ADR-0024) get the same structured envelope so the
	// agent sees retryable/suggestion instead of a raw SQLITE_BUSY string.
	// ponytail: retryable:true for all runtime errors here — the common one is
	// transient (busy); the rare non-retryable ones (marshal/disk) self-limit
	// on one retry. Sniff the sqlite code only if that becomes a real problem.
	b, merr := json.Marshal(struct {
		Status     string `json:"status"`
		Error      string `json:"error"`
		Message    string `json:"message"`
		Retryable  bool   `json:"retryable"`
		Suggestion string `json:"suggestion"`
	}{
		Status:     "error",
		Error:      "internal_error",
		Message:    err.Error(),
		Retryable:  true,
		Suggestion: "retry after a short backoff",
	})
	if merr != nil {
		return mcp.NewToolResultError(err.Error())
	}
	return mcp.NewToolResultError(string(b))
}
