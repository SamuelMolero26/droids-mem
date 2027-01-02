package main

import (
	"github.com/samuelmolero26/droids-mem/internal/store"
	"github.com/spf13/cobra"
)

var schemaDefinitions = map[string]any{
	"skill-rules": map[string]any{
		"command":     "skill-rules",
		"description": "Project-bound skill applicability. FILE is a relative SKILL.md path; ID is a full user_rule ID.",
		"subcommands": map[string]string{
			"review FILE ID":               "Suspend previous verdict and return rule, skill revision and single-use ticket.",
			"judge FILE ID TICKET VERDICT": "Record applicable, not_applicable or unsure. With applicable, --text is the short instruction the agent sees; all rules of a skill share 160 bytes.",
			"refresh FILE":                 "Read the approved rules as {rules:[{id,text}],needs_review:[id],needs_review_total:int} without recording usage.",
			"inject DIR":                   "Print the approved rules of DIR/SKILL.md as plain text, or nothing. Always exits 0.",
		},
		"encoded_response_max_bytes": store.MaxContextResponseBytes,
	},
	"save": map[string]any{
		"command":     "save",
		"description": "Save a structured memory",
		"constraints": map[string]any{
			"combined_payload_max_bytes": store.MaxMemoryPayloadBytes,
			"combined_payload_fields":    []string{"title", "what", "learned", "tags"},
		},
		"flags": []map[string]any{
			{"name": "task-type", "type": "string", "required": true, "description": "Task type identifier, e.g. crm_upload"},
			{"name": "kind", "type": "enum", "required": true, "values": []string{"error_resolution", "task_pattern", "user_rule", "session_summary"}},
			{"name": "title", "type": "string", "required": true, "description": "Short title for the memory"},
			{"name": "what", "type": "string", "required": true, "description": "What happened"},
			{"name": "learned", "type": "string", "required": true, "description": "What to do next time"},
			{"name": "tags", "type": "string", "required": false, "description": "Space-delimited tags"},
			{"name": "scope", "type": "enum", "required": false, "values": []string{"personal", "shared"}, "default": "personal", "description": "Memory scope"},
			{"name": "session-id", "type": "string", "required": false, "description": "Group saves in one run (auto-generated if omitted)"},
			{"name": "force", "type": "bool", "required": false, "default": false, "description": "Overwrite existing memory (HITL correction)"},
			{"name": "dry-run", "type": "bool", "required": false, "default": false, "description": "Preview without writing, exits 10"},
		},
	},
	"search": map[string]any{
		"command":     "search",
		"description": "Full-text search over stored memories",
		"flags": []map[string]any{
			{"name": "query", "type": "string", "required": true, "description": "Search terms"},
			{"name": "task-type", "type": "string", "required": false, "description": "Filter by task type"},
			{"name": "kind", "type": "enum", "required": false, "values": []string{"error_resolution", "task_pattern", "user_rule", "session_summary"}},
			{"name": "limit", "type": "int", "required": false, "default": 5, "max": 20},
		},
	},
	"context": map[string]any{
		"command":     "context",
		"description": "Load start-of-run context bundle (two-tier: always + browse)",
		"flags": []map[string]any{
			{"name": "task-type", "type": "string", "required": true, "description": "Task type to load context for"},
			{"name": "query", "type": "string", "required": false, "description": "FTS query for browse-tier ranking; absent or punctuation-only ranks the tier by recency instead; invalid with --mode refresh"},
			{"name": "mode", "type": "enum", "required": false, "values": []string{"orient", "deep", "refresh"}, "default": "orient", "description": "Retrieval depth: orient = newest rules in full + titles of older rules and lessons; deep = more rules and lessons in full, within the same byte budget; refresh = newest rules and last session"},
		},
		"encoded_response_max_bytes": store.MaxContextResponseBytes,
		"response": map[string]any{
			"task_type":        "string",
			"last_session":     "ContextMemory? (always tier; full body or recoverable stub)",
			"user_rules":       "[]ContextMemory (always tier; full bodies prioritized, then stubs)",
			"user_rules_total": "int (count of all user_rule rows for task_type)",
			"browse":           "[]ContextMemory (orient: titles of older rules and ranked lessons; deep: ranked full lessons or stubs; refresh: empty)",
			"stubbed_count":    "int? (returned memories without complete bodies)",
			"omitted_count":    "int? (mode-eligible memories excluded by the encoded byte budget)",
			"omitted_by_kind":  "object? (omitted counts keyed by memory kind)",
			"reason":           "string? (encoded_response_budget when budget changed the result)",
		},
	},
	"list": map[string]any{
		"command":     "list",
		"description": "List recent memories",
		"flags": []map[string]any{
			{"name": "task-type", "type": "string", "required": false},
			{"name": "kind", "type": "enum", "required": false, "values": []string{"error_resolution", "task_pattern", "user_rule", "session_summary"}},
			{"name": "limit", "type": "int", "required": false, "default": 20, "max": 100},
		},
	},
	"get": map[string]any{
		"command":     "get",
		"description": "Get a single memory by ID",
		"flags": []map[string]any{
			{"name": "id", "type": "string", "required": true, "description": "Memory ID with mem_ prefix"},
		},
	},
	"doctor": map[string]any{
		"command":     "doctor",
		"description": "Check FTS integrity, rebuild if divergent, optimize, VACUUM; or emit a stats report",
		"flags": []map[string]any{
			{"name": "scrub-stats", "type": "bool", "required": false, "default": false, "description": "Emit scrub-coverage report instead of the FTS pipeline"},
		},
		"response": map[string]any{
			"status":          "string",
			"integrity_ok":    "bool",
			"rebuilt":         "bool",
			"optimized":       "bool",
			"vacuumed":        "bool",
			"bytes_before":    "int64",
			"bytes_after":     "int64",
			"bytes_freed":     "int64",
			"integrity_error": "string? (present when integrity_ok=false)",
		},
	},
}

func newSchemaCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schema [command]",
		Short: "Show parameter schema for a command (or all commands)",
		Example: `  droids-mem schema
  droids-mem schema save
  droids-mem schema search`,
		// Schema prints static metadata only — no DB reads, safe to expose
		// even when the boot gate would otherwise block normal operation.
		Annotations: map[string]string{bootGateBypass: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				writeJSON(schemaDefinitions)
				return nil
			}
			def, ok := schemaDefinitions[args[0]]
			if !ok {
				writeError("not_found", "no schema for command "+args[0], false,
					withSuggestion("run 'droids-mem schema' to list all commands"),
				)
				exitWith(ExitNotFound)
			}
			writeJSON(def)
			return nil
		},
	}
}
