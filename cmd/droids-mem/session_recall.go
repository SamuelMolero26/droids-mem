package main

import (
	"context"
	"math"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samuelmolero26/droids-mem/internal/state"
	"github.com/samuelmolero26/droids-mem/internal/store"
)

const (
	recallTermLimit = 64
	// Rates from the labelled issue 232 prompt replay. Count either a rare
	// title match or two corroborating terms. The BM25 comparison is within
	// one query, since raw scores from different queries aren't comparable.
	recallScoreRate = 0.75
)

var recallStopWords = func() map[string]bool {
	words := strings.Fields(`the and for with that this from into not but are was were has have had you your our its it's
	can could should would will shall may might must does did done doing how what when where which who whom why then than
	them they their there here about after before over under out off again once only own same too very just also any all each
	few more most other some such nor now get got let lets make made use used using want need needs like one two new via per
	yes she him her his hers been being because while until against between through during both explain tell show give pull
	please me my we us do is in on of to a an or if so no as at by be it
	el la los las un una unos unas de del al a y e o u que qué como cómo para por con sin en es son esto esta este ese esa eso
	lo le les se me mi tu su sus nos yo vos ya no si sí mas más muy hay fue ser estar está podes podés puedes podemos
	traerme explicarme explicame decime dame funciona empezar cuando cuándo donde dónde cual cuál cada hace falta antes mis uno`)
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}()

func recallTerms(prompt string) (terms, issues []string) {
	scrubbed, issues := recallIssueReferences(strings.ToLower(prompt))
	seen := make(map[string]bool)
	for _, word := range strings.Fields(scrubbed) {
		term := strings.Trim(word, ".,:;?!'()\"[]{}<>@`¿¡")
		if !seen[term] && !recallStopWords[term] && strings.ContainsFunc(term, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsDigit(r)
		}) {
			seen[term] = true
			terms = append(terms, term)
		}
	}
	if len(terms) > recallTermLimit {
		// Retain the opening context and the request that often follows a paste.
		terms = append(terms[:recallTermLimit/2], terms[len(terms)-recallTermLimit/2:]...)
	}
	return terms, issues
}

func hookRecall(ctx context.Context, s *store.Store, sessionID, taskType, prompt string) []store.SearchResult {
	taskType = strings.ToLower(strings.TrimSpace(taskType))
	terms, issues := recallTerms(prompt)
	if taskType == "" || len(terms)+len(issues) == 0 {
		return nil
	}
	injected, err := state.InjectedSet(sessionID)
	if err != nil {
		return nil // state is required to prevent repeating a suggestion
	}
	if len(issues) != 0 {
		picks, err := s.RecallIssues(ctx, taskType, issues, injected, relevancePullLimit)
		if err != nil {
			return nil
		}
		return recordHookRecall(sessionID, picks)
	}
	resp, err := s.Search(ctx, store.SearchRequest{
		Query: strings.Join(terms, " "), TaskType: taskType, Limit: maxRelevanceCandidates,
	})
	if err != nil || len(resp.Results) == 0 {
		return nil // recall is best-effort and must never block the prompt
	}
	ids := make([]string, 0, len(resp.Results))
	for _, hit := range resp.Results {
		if !injected[hit.ID] {
			ids = append(ids, hit.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	projectSize, evidence, err := s.RecallEvidence(ctx, taskType, terms, ids)
	if err != nil {
		return nil
	}
	ranked := selectRecall(resp.Results, func(id string) bool {
		match, ok := evidence[id]
		return ok && recallCandidateMatch(match, projectSize)
	})
	return recordHookRecall(sessionID, ranked)
}

// selectRecall preserves search order and anchors the rate to the first eligible hit.
func selectRecall(hits []store.SearchResult, eligible func(string) bool) []store.SearchResult {
	var ranked []store.SearchResult
	for _, hit := range hits {
		if !eligible(hit.ID) {
			continue
		}
		if len(ranked) == 0 || meetsRelativeRate(ranked[0].Score, hit.Score) {
			ranked = append(ranked, hit)
			if len(ranked) == relevancePullLimit {
				break
			}
		}
	}
	return ranked
}

// meetsRelativeRate reports whether the magnitude -score reaches
// recallScoreRate of the magnitude -anchorScore. Finite scores are compared
// in exact rational arithmetic, matching RecallSelection.lean for every
// float64 input; the float64 product can round across the boundary.
// Non-finite scores keep the previous float64 comparison.
func meetsRelativeRate(anchorScore, score float64) bool {
	if math.IsNaN(anchorScore) || math.IsNaN(score) || math.IsInf(anchorScore, 0) || math.IsInf(score, 0) {
		return -score >= -anchorScore*recallScoreRate
	}
	anchor := new(big.Rat).SetFloat64(-anchorScore)
	magnitude := new(big.Rat).SetFloat64(-score)
	rate := new(big.Rat).SetFloat64(recallScoreRate)
	threshold := new(big.Rat).Mul(anchor, rate)
	return magnitude.Cmp(threshold) >= 0
}

func recordHookRecall(sessionID string, picks []store.SearchResult) []store.SearchResult {
	ids := make([]string, 0, len(picks))
	for _, hit := range picks {
		ids = append(ids, hit.ID)
	}
	if err := state.RecordInjected(sessionID, ids); err != nil {
		return nil // do not surface suggestions that could be repeated
	}
	return picks
}

func recallCandidateMatch(matches []store.RecallTermMatch, projectSize int) bool {
	var supporting int
	var rareTitle, singletonTitle bool
	for _, match := range matches {
		// Exact integer forms of the 2% and 20% rates, mirroring RecallGate.lean.
		if match.Documents <= projectSize/5 {
			supporting++
		}
		rareTitle = rareTitle || match.InTitle && match.Documents <= projectSize/50
		singletonTitle = singletonTitle || match.InTitle && match.Documents == 1
	}
	// In projects with fewer than 50 memories no term can reach 2%. A unique
	// title word still needs another matching word when the sample is that small.
	return rareTitle || supporting >= 2 || projectSize < 50 && singletonTitle && len(matches) >= 2
}

// recallIssueReferences scans the complete prompt for #digits references
// bounded by non-word characters, so punctuation-delimited forms such as
// "issue:#232" and "#232/#293" keep their exact identity. Valid references
// are removed from the scrubbed prompt so they cannot leak into term search.
func recallIssueReferences(prompt string) (string, []string) {
	seen := make(map[string]bool)
	var issues []string
	var scrubbed strings.Builder
	scrubbed.Grow(len(prompt))
	for offset := 0; offset < len(prompt); {
		relative := strings.IndexByte(prompt[offset:], '#')
		if relative < 0 {
			scrubbed.WriteString(prompt[offset:])
			break
		}
		start := offset + relative
		end := start + 1
		for end < len(prompt) && prompt[end] >= '0' && prompt[end] <= '9' {
			end++
		}
		before, _ := utf8.DecodeLastRuneInString(prompt[:start])
		after, _ := utf8.DecodeRuneInString(prompt[end:])
		if end == start+1 || recallWordRune(before) || before == '#' || recallWordRune(after) {
			scrubbed.WriteString(prompt[offset : start+1])
			offset = start + 1
			continue
		}
		scrubbed.WriteString(prompt[offset:start])
		scrubbed.WriteByte(' ')
		issue := prompt[start:end]
		if !seen[issue] && len(issues) < recallTermLimit {
			seen[issue] = true
			issues = append(issues, issue)
		}
		offset = end
	}
	return scrubbed.String(), issues
}

func recallWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}
