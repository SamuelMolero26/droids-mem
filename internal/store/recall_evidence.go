package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RecallTermMatch describes a candidate's FTS match for one query term.
type RecallTermMatch struct {
	Documents int
	InTitle   bool
}

// RecallEvidence examines existing candidates using the same tokenizer as
// Search. Term frequencies count the project's documents, even outside the
// candidate window. Title highlighting is needed only for candidates.
func (s *Store) RecallEvidence(ctx context.Context, taskType string, terms, candidateIDs []string) (int, map[string][]RecallTermMatch, error) {
	if err := s.checkProject(taskType); err != nil {
		return 0, nil, err
	}
	phrases := make([]string, len(terms))
	for i, term := range terms {
		phrases[i] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	}
	// Marshaling slices of strings cannot fail.
	queryTerms, _ := json.Marshal(phrases)
	ids, _ := json.Marshal(candidateIDs)
	rows, err := s.db.QueryContext(ctx, `
		WITH terms AS (SELECT key, value FROM json_each(?)),
		     candidates AS (SELECT value FROM json_each(?)),
		     matches AS MATERIALIZED (
		         SELECT terms.key, m.id,
		                CASE WHEN m.id IN candidates
		                THEN m.title <> highlight(memories_fts, 0, char(1), char(2)) ELSE 0 END AS in_title
		         FROM terms CROSS JOIN memories_fts
		         JOIN memories m ON m.rowid = memories_fts.rowid
		         WHERE memories_fts MATCH terms.value AND m.task_type = ?
		     ),
		     frequencies AS (SELECT key, count(*) AS documents FROM matches GROUP BY key)
		SELECT matches.id, matches.in_title, frequencies.documents,
		       (SELECT count(*) FROM memories WHERE task_type = ?)
		FROM matches JOIN frequencies ON frequencies.key = matches.key
		WHERE matches.id IN candidates`, string(queryTerms), string(ids), taskType, taskType)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()

	evidence := make(map[string][]RecallTermMatch, len(candidateIDs))
	var projectSize int
	for rows.Next() {
		var id string
		var term RecallTermMatch
		if err := rows.Scan(&id, &term.InTitle, &term.Documents, &projectSize); err != nil {
			return 0, nil, err
		}
		evidence[id] = append(evidence[id], term)
	}
	return projectSize, evidence, rows.Err()
}

// RecallIssues serves a request with an explicit issue reference. Raw exact
// checking runs before the result limit so bare numbers can't crowd it out.
func (s *Store) RecallIssues(ctx context.Context, taskType string, issues []string, seen map[string]bool, limit int) ([]SearchResult, error) {
	if err := s.checkProject(taskType); err != nil {
		return nil, err
	}
	refs, _ := json.Marshal(issues)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, kind, title, what, learned, tags, `+conflictsColumn+`
		FROM memories m
		WHERE task_type = ? AND EXISTS (
		    SELECT 1 FROM json_each(?) AS ref
		    WHERE instr(title, ref.value) > 0 OR instr(what, ref.value) > 0 OR
		          instr(learned, ref.value) > 0 OR instr(tags, ref.value) > 0
		)
		ORDER BY created_at DESC, id DESC`, taskType, string(refs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var titles, bodies []SearchResult
	for len(titles) < limit && rows.Next() {
		var result SearchResult
		var what, tags string
		var conflicts sql.NullString
		if err := rows.Scan(&result.ID, &result.Kind, &result.Title, &what, &result.Learned, &tags, &conflicts); err != nil {
			return nil, err
		}
		if seen[result.ID] {
			continue
		}
		result.TaskType = taskType
		result.ConflictsWith = conflictIDs(conflicts)
		if hasIssueReference(result.Title, issues) {
			titles = append(titles, result)
		} else if len(bodies) < limit && (hasIssueReference(what, issues) ||
			hasIssueReference(result.Learned, issues) || hasIssueReference(tags, issues)) {
			bodies = append(bodies, result)
		}
	}
	return append(titles, bodies[:min(len(bodies), limit-len(titles))]...), rows.Err()
}

func hasIssueReference(text string, issues []string) bool {
	for _, issue := range issues {
		if containsIssueReference(text, issue) {
			return true
		}
	}
	return false
}

// containsIssueReference verifies a literal issue token, including its #.
func containsIssueReference(text, issue string) bool {
	if issue == "" {
		return false
	}
	for start := 0; start < len(text); {
		index := strings.Index(text[start:], issue)
		if index < 0 {
			return false
		}
		index += start
		start = index + len(issue)
		before, _ := utf8.DecodeLastRuneInString(text[:index])
		after, _ := utf8.DecodeRuneInString(text[start:])
		if !issueWordRune(before) && before != '#' && !issueWordRune(after) {
			return true
		}
	}
	return false
}

func issueWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}
