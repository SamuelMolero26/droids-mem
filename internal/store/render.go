package store

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samuelmolero26/droids-mem/internal/toon"
)

// column is one candidate field of an agent-facing table.
type column struct {
	name  string
	value func(m *ContextMemory) string
}

// writeMemories writes one table, leaving out columns that are empty in every
// row. The kind is the table name, so it is not repeated per row.
func writeMemories(b *strings.Builder, name string, rows []ContextMemory, now time.Time) {
	if len(rows) == 0 {
		return
	}
	cols := slices.DeleteFunc([]column{
		{"id", func(m *ContextMemory) string { return ShortID(m.ID) }},
		{"title", func(m *ContextMemory) string { return m.Title }},
		{"learned", func(m *ContextMemory) string { return m.Learned }},
		{"age_days", func(m *ContextMemory) string { return ageDays(m.AuthoredAt, now) }},
		{"pinned", func(m *ContextMemory) string {
			if m.Pinned {
				return "yes"
			}
			return ""
		}},
		{"conflicts_with", func(m *ContextMemory) string { return ShortIDs(m.ConflictsWith, " ") }},
	}, func(c column) bool {
		return !slices.ContainsFunc(rows, func(m ContextMemory) bool { return c.value(&m) != "" })
	})
	keys := make([]string, len(cols))
	for i, c := range cols {
		keys[i] = c.name
	}
	b.WriteString(toon.Header(name, len(rows), keys))
	for i := range rows {
		vals := make([]string, len(cols))
		for j, c := range cols {
			vals[j] = c.value(&rows[i])
		}
		b.WriteString(toon.Row(vals...))
	}
}

// ageDays is the lesson's age. An agent cannot tell how old a unix time is
// without knowing the date, and the timestamp costs more tokens.
func ageDays(authoredAt int64, now time.Time) string {
	return strconv.FormatInt(max(0, now.Unix()-authoredAt)/86400, 10)
}

// ShortIDs joins the short form of each id with sep.
func ShortIDs(ids []string, sep string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = ShortID(id)
	}
	return strings.Join(out, sep)
}

// RenderContext encodes a bundle for an agent. Rows with and without a body go
// in separate tables, in priority order.
func RenderContext(sessionID string, r *ContextResponse, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "session_id: %s\n", sessionID)
	empty := b.Len()
	if r.LastSession != nil {
		writeMemories(&b, "last_session", []ContextMemory{*r.LastSession}, now)
	}
	writeMemories(&b, "user_rule", r.UserRules, now)
	var kinds []string
	byKind := map[string][]ContextMemory{}
	for _, m := range r.Browse {
		if _, ok := byKind[m.Kind]; !ok {
			kinds = append(kinds, m.Kind)
		}
		byKind[m.Kind] = append(byKind[m.Kind], m)
	}
	for _, k := range kinds {
		writeMemories(&b, k, byKind[k], now)
	}
	if len(r.PendingReviews) > 0 {
		b.WriteString(toon.Header("pending_reviews", len(r.PendingReviews), []string{"id", "title", "other_id", "other_title"}))
		for i, p := range r.PendingReviews {
			// One new lesson often has several reviews; its title is sent once.
			if i > 0 && p.ID == r.PendingReviews[i-1].ID {
				p.Title = ""
			}
			b.WriteString(toon.Row(ShortID(p.ID), p.Title, ShortID(p.OtherID), p.OtherTitle))
		}
	}
	if r.OmittedCount > 0 {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(r.OmittedByKind)) {
			parts = append(parts, fmt.Sprintf("%d %s", r.OmittedByKind[k], k))
		}
		fmt.Fprintf(&b, "omitted: %s\n", strings.Join(parts, ", "))
	}
	switch {
	case b.Len() == empty:
		b.WriteString("no lessons yet")
	case r.OmittedCount > 0:
		b.WriteString("help: mem_get opens an id in full; mem_search finds omitted lessons")
	case r.StubbedCount > 0:
		b.WriteString("help: mem_get opens an id in full")
	}
	return strings.TrimRight(b.String(), "\n")
}

// RenderSearch encodes search results for an agent. The project is a column
// only when results can come from more than one.
func RenderSearch(r SearchCompactResponse, allProjects bool, now time.Time) string {
	if len(r.Results) == 0 {
		return fmt.Sprintf("results: 0\n%s", r.Message)
	}
	conflicts := slices.ContainsFunc(r.Results, func(m SearchCompactRow) bool { return len(m.ConflictsWith) > 0 })
	keys := []string{"id"}
	if allProjects {
		keys = append(keys, "task_type")
	}
	keys = append(keys, "kind", "title", "learned_preview", "age_days")
	if conflicts {
		keys = append(keys, "conflicts_with")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "results[%d of %d]{%s}:\n", len(r.Results), r.Total, strings.Join(keys, ","))
	for _, m := range r.Results {
		vals := []string{ShortID(m.ID)}
		if allProjects {
			vals = append(vals, m.TaskType)
		}
		vals = append(vals, m.Kind, m.Title, m.LearnedPreview, ageDays(m.AuthoredAt, now))
		if conflicts {
			vals = append(vals, ShortIDs(m.ConflictsWith, " "))
		}
		b.WriteString(toon.Row(vals...))
	}
	for _, h := range r.Help {
		fmt.Fprintf(&b, "help: %s\n", h)
	}
	return strings.TrimRight(b.String(), "\n")
}
