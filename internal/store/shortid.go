package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// shortIDLen keeps 40 random bits of the ULID: two of 10,000 lessons share an
// ending about once in 20,000 corpora, and resolveID refuses to guess then.
const shortIDLen = 8

var (
	reMemoryID = regexp.MustCompile(`^mem_[0-9A-Z]{26}$`)
	// A complete JSON string value. Inside authored text the quotes are
	// escaped, so an id a lesson mentions is never rewritten.
	reMemoryIDValue = regexp.MustCompile(`"mem_[0-9A-Z]{26}"`)
	reShortID       = regexp.MustCompile(`^(?i:mem_)?([0-9A-Za-z]{8})$`)
)

// ShortID is the form of a memory id shown to agents. A full id costs about 33
// tokens and a short one 13, and a bundle lists dozens. Stored ids stay full.
func ShortID(id string) string {
	if !reMemoryID.MatchString(id) {
		return id
	}
	return strings.ToLower(id[len(id)-shortIDLen:])
}

// ShortenIDs applies ShortID to every memory id value in an encoded payload.
func ShortenIDs(payload []byte) []byte {
	return reMemoryIDValue.ReplaceAllFunc(payload, func(v []byte) []byte {
		return []byte(`"` + ShortID(string(v[1:len(v)-1])) + `"`)
	})
}

// resolveID expands a short id within the bound project. A full or unknown id
// is returned unchanged for the caller's own lookup to accept or refuse.
func (s *Store) resolveID(ctx context.Context, field, id string) (string, error) {
	id = strings.TrimSpace(id)
	m := reShortID.FindStringSubmatch(id)
	if m == nil {
		return id, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM memories
		WHERE substr(id, -8) = ? AND (? IS NULL OR task_type = ?) ORDER BY id LIMIT 5`,
		strings.ToUpper(m[1]), s.project, s.project)
	if err != nil {
		return "", fmt.Errorf("resolve id: %w", err)
	}
	defer rows.Close()
	var full []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return "", fmt.Errorf("resolve id: %w", err)
		}
		full = append(full, f)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("resolve id: %w", err)
	}
	switch len(full) {
	case 0:
		return id, nil
	case 1:
		return full[0], nil
	}
	return "", &ValidationError{
		Field: field, Code: "ambiguous_id", Retryable: true,
		Message:    "more than one memory has this short id",
		Suggestion: "retry with a full id: " + strings.Join(full, ", "),
	}
}
