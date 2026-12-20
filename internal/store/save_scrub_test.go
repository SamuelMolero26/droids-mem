package store_test

import (
	"context"
	"errors"
	"github.com/samuelmolero26/droids-mem/internal/scrub"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"slices"
	"strings"
	"testing"
)

// --- merged from save_scrub_test.go ---

// ---------- scope ----------

func TestSave_RejectsInvalidScope(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Scope = "team"
	_, err := s.Save(context.Background(), req)
	assertNoMemoryRows(t, s)
	ve := mustValidationError(t, err)
	const message = "must be 'personal' or 'shared'"
	if ve.Code != "" || ve.Field != "scope" || ve.Message != message || !ve.Retryable {
		t.Errorf("code=%q field=%q message=%q retryable=%t; want empty code, scope, %q, true",
			ve.Code, ve.Field, ve.Message, ve.Retryable, message)
	}
}

// ---------- field caps ----------

// Field caps are byte limits (CONTEXT.md "Field cap"), so multi-byte runes
// count at their UTF-8 width: 67 three-byte CJK runes = 201 bytes > 200.
func TestSave_FieldTooLarge_Title_CountsBytes(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Title = strings.Repeat("世", store.MaxTitleLen/3+1)
	_, err := s.Save(context.Background(), req)
	ve := mustValidationError(t, err)
	if ve.Code != "field_too_large" || ve.Field != "title" {
		t.Errorf("code/field = %q/%q, want field_too_large/title", ve.Code, ve.Field)
	}
	if ve.Actual != len(req.Title) {
		t.Errorf("actual = %d, want byte length %d", ve.Actual, len(req.Title))
	}
}

func TestSave_FieldTooLarge_What(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.What = strings.Repeat("x", store.MaxWhatLen+1)
	_, err := s.Save(context.Background(), req)
	ve := mustValidationError(t, err)
	if ve.Code != "field_too_large" || ve.Field != "what" {
		t.Errorf("code/field = %q/%q, want field_too_large/what", ve.Code, ve.Field)
	}
}

func TestSave_FieldTooLarge_Learned(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Learned = strings.Repeat("y", store.MaxLearnedLen+1)
	_, err := s.Save(context.Background(), req)
	ve := mustValidationError(t, err)
	if ve.Code != "field_too_large" || ve.Field != "learned" {
		t.Errorf("code/field = %q/%q, want field_too_large/learned", ve.Code, ve.Field)
	}
}

func TestSave_FieldTooLarge_Tags(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Tags = strings.Repeat("z ", store.MaxTagsLen)
	_, err := s.Save(context.Background(), req)
	ve := mustValidationError(t, err)
	if ve.Code != "field_too_large" || ve.Field != "tags" {
		t.Errorf("code/field = %q/%q, want field_too_large/tags", ve.Code, ve.Field)
	}
}

func TestSave_CombinedPayloadCap(t *testing.T) {
	tests := []struct {
		name    string
		tagSize int
		wantErr bool
	}{
		{name: "exact cap", tagSize: 44},
		{name: "one byte over", tagSize: 45, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStore(t)
			req := validReq()
			req.Title = strings.Repeat("t", 100)
			req.What = strings.Repeat("w", 2000)
			req.Learned = strings.Repeat("l", 4000)
			req.Tags = strings.Repeat("z", tt.tagSize)

			_, err := s.Save(context.Background(), req)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("Save at exact combined cap: %v", err)
				}
				return
			}

			ve := mustValidationError(t, err)
			if ve.Code != "memory_payload_too_large" || ve.Field != "memory" {
				t.Fatalf("code/field = %q/%q, want memory_payload_too_large/memory", ve.Code, ve.Field)
			}
			if ve.Limit != store.MaxMemoryPayloadBytes || ve.Actual != store.MaxMemoryPayloadBytes+1 {
				t.Errorf("limit/actual = %d/%d, want %d/%d",
					ve.Limit, ve.Actual, store.MaxMemoryPayloadBytes, store.MaxMemoryPayloadBytes+1)
			}
			if !ve.Retryable || ve.Suggestion == "" {
				t.Error("combined payload rejection must be retryable and actionable")
			}
		})
	}
}

// ---------- tag pre-scrub ----------

func TestSave_TagContainsSecret(t *testing.T) {
	tests := []struct{ name, tag, pattern string }{
		{"email", "alice@example.com", "email"},
		{"AWS key example", "AKIAIOSFODNN7EXAMPLE", "aws_key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStore(t)
			req := validReq()
			req.Tags = "hubspot " + tt.tag + " phone"
			_, err := s.Save(context.Background(), req)
			assertNoMemoryRows(t, s)
			ve := mustValidationError(t, err)
			if ve.Code != "tag_contains_secret" || ve.Field != "tags" || !ve.Retryable {
				t.Errorf("code=%q field=%q retryable=%t; want tag_contains_secret, tags, true",
					ve.Code, ve.Field, ve.Retryable)
			}
			if !slices.Equal(ve.OffendingTags, []string{tt.tag}) {
				t.Errorf("offending_tags = %v, want [%s]", ve.OffendingTags, tt.tag)
			}
			if !slices.Contains(ve.MatchedPatterns, tt.pattern) {
				t.Errorf("matched_patterns = %v, want to contain %q", ve.MatchedPatterns, tt.pattern)
			}
		})
	}
}

// Identifier fields (task_type, session_id) are persisted unscrubbed, so any
// scrub-detector hit must strict-reject the save — mirror of the tags policy
// above.
func TestSave_RejectsSecretInIdentifiers(t *testing.T) {
	s := newTestStore(t)

	secretTaskType := "sk-ant-" + strings.Repeat("a", 50)
	req := store.SaveRequest{
		TaskType: secretTaskType,
		Kind:     "task_pattern",
		Title:    "t",
		What:     "w",
		Learned:  "l",
	}
	_, err := s.Save(context.Background(), req)
	ve := mustValidationError(t, err)
	if ve.Code != "task_type_contains_secret" || ve.Field != "task_type" {
		t.Fatalf("got code=%q field=%q, want task_type_contains_secret/task_type", ve.Code, ve.Field)
	}
	if !ve.Retryable {
		t.Fatal("identifier secret rejection must be retryable")
	}

	req.TaskType = "crm_upload"
	req.SessionID = "sess_x7Kp9q2mNv8wLz4r" // benign — must save
	if _, err := s.Save(context.Background(), req); err != nil {
		t.Fatalf("benign session_id rejected: %v", err)
	}

	req.Title = "different title entirely for new fingerprint"
	req.Learned = "another lesson body to avoid dedupe"
	req.SessionID = "ghp_" + strings.Repeat("A", 36)
	_, err = s.Save(context.Background(), req)
	ve = mustValidationError(t, err)
	if ve.Code != "session_id_contains_secret" {
		t.Fatalf("got code=%q, want session_id_contains_secret", ve.Code)
	}
}

// ---------- scrub on text fields ----------

func TestSave_ScrubsEmailFromLearned(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Learned = "Reach out to alice@example.com when the upload fails"
	resp, err := s.Save(context.Background(), req)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if resp.Scrub == nil {
		t.Fatal("expected scrub block in response")
	}
	if resp.Scrub.RedactionCount != 1 {
		t.Errorf("redaction_count = %d, want 1", resp.Scrub.RedactionCount)
	}
	if resp.Scrub.PerPatternCounts["email"] != 1 {
		t.Errorf("email count = %d, want 1", resp.Scrub.PerPatternCounts["email"])
	}
	if !slices.Contains(resp.Scrub.FieldsRedacted, "learned") {
		t.Errorf("fields_redacted = %v, want to contain 'learned'", resp.Scrub.FieldsRedacted)
	}
	if resp.Scrub.PatternVersion != scrub.Version {
		t.Errorf("pattern_version = %d, want %d", resp.Scrub.PatternVersion, scrub.Version)
	}

	stored := readLearned(t, s, resp.ID)
	if strings.Contains(stored, "alice@example.com") {
		t.Errorf("stored learned still contains raw email: %q", stored)
	}
	if !strings.Contains(stored, "[EMAIL]") {
		t.Errorf("stored learned missing [EMAIL] token: %q", stored)
	}
}

// ---------- empty-after-scrub ----------

func TestSave_EmptyAfterScrub_RejectsLearned(t *testing.T) {
	s := newTestStore(t)
	req := validReq()
	req.Learned = "alice@example.com bob@example.com"
	_, err := s.Save(context.Background(), req)
	assertNoMemoryRows(t, s)
	ve := mustValidationError(t, err)
	if ve.Code != "scrub_emptied_learned" {
		t.Errorf("code = %q, want 'scrub_emptied_learned'", ve.Code)
	}
	if ve.Field != "learned" {
		t.Errorf("field = %q, want 'learned'", ve.Field)
	}
	if ve.Retryable {
		t.Error("scrub_emptied_learned should NOT be retryable")
	}
	if ve.Scrub == nil {
		t.Fatal("expected scrub block on scrub_emptied_learned error")
	}
	if ve.Scrub.RedactionCount < 2 {
		t.Errorf("expected at least 2 redactions in scrub block, got %d", ve.Scrub.RedactionCount)
	}
}

// ---------- skip responses echo matched row ----------

func TestSave_SkipDuplicateEchoesMatchedRow(t *testing.T) {
	s := newTestStore(t)
	first, err := s.Save(context.Background(), validReq())
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	second, err := s.Save(context.Background(), validReq())
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if second.Status != "skipped" || second.Reason != "duplicate" {
		t.Fatalf("expected skipped/duplicate, got status=%q reason=%q", second.Status, second.Reason)
	}
	if second.MatchedID != first.ID {
		t.Errorf("matched_id = %q, want %q", second.MatchedID, first.ID)
	}
	if second.MatchedTitle != validReq().Title {
		t.Errorf("matched_title = %q, want %q", second.MatchedTitle, validReq().Title)
	}
	if second.MatchedLearned != validReq().Learned {
		t.Errorf("matched_learned = %q, want %q", second.MatchedLearned, validReq().Learned)
	}
}

// ---------- helpers ----------

func mustValidationError(t *testing.T, err error) *store.ValidationError {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var ve *store.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *store.ValidationError, got %T: %v", err, err)
	}
	return ve
}

func readLearned(t *testing.T, s *store.Store, id string) string {
	t.Helper()
	var learned string
	if err := s.DB().QueryRow(`SELECT learned FROM memories WHERE id = ?`, id).Scan(&learned); err != nil {
		t.Fatalf("read learned: %v", err)
	}
	return learned
}

// --- merged from scrub_stats_test.go ---

func TestScrubStats_EmptyCorpus(t *testing.T) {
	s := newTestStore(t)

	rep, err := s.ScrubStats()
	if err != nil {
		t.Fatalf("ScrubStats: %v", err)
	}
	if rep.Status != "ok" {
		t.Errorf("status = %q, want 'ok'", rep.Status)
	}
	if rep.RowsTotal != 0 || rep.RowsWithRedactions != 0 || rep.TotalRedactions != 0 {
		t.Errorf("expected zeros, got total=%d redacted=%d redactions=%d",
			rep.RowsTotal, rep.RowsWithRedactions, rep.TotalRedactions)
	}
	if rep.RedactionRate != 0 {
		t.Errorf("redaction_rate = %v, want 0", rep.RedactionRate)
	}
	if len(rep.PerPattern) != 0 {
		t.Errorf("per_pattern = %v, want empty", rep.PerPattern)
	}
	if rep.PatternVersion != scrub.Version {
		t.Errorf("pattern_version = %d, want %d", rep.PatternVersion, scrub.Version)
	}
}

func TestScrubStats_AggregatesAcrossRows(t *testing.T) {
	s := newTestStore(t)

	clean := validReq()
	clean.Title = "clean lesson title"
	if _, err := s.Save(context.Background(), clean); err != nil {
		t.Fatalf("save clean: %v", err)
	}

	withEmail := validReq()
	withEmail.Title = "lesson with email contact"
	withEmail.What = "Reach out to alice@example.com for the schema"
	if _, err := s.Save(context.Background(), withEmail); err != nil {
		t.Fatalf("save with email: %v", err)
	}

	withKeyAndIP := validReq()
	withKeyAndIP.Title = "lesson host plus token"
	withKeyAndIP.What = "Host 192.168.1.42 needs token ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"
	withKeyAndIP.Learned = "Rotate tokens nightly and pin the bastion host."
	if _, err := s.Save(context.Background(), withKeyAndIP); err != nil {
		t.Fatalf("save with secrets: %v", err)
	}

	rep, err := s.ScrubStats()
	if err != nil {
		t.Fatalf("ScrubStats: %v", err)
	}
	if rep.RowsTotal != 3 {
		t.Errorf("rows_total = %d, want 3", rep.RowsTotal)
	}
	if rep.RowsWithRedactions != 2 {
		t.Errorf("rows_with_redactions = %d, want 2", rep.RowsWithRedactions)
	}
	if rep.TotalRedactions != 3 {
		t.Errorf("total_redactions = %d, want 3 (email + ip + token)", rep.TotalRedactions)
	}
	wantRate := 2.0 / 3.0
	if rep.RedactionRate < wantRate-1e-9 || rep.RedactionRate > wantRate+1e-9 {
		t.Errorf("redaction_rate = %v, want ~%v", rep.RedactionRate, wantRate)
	}
	if rep.PerPattern["email"] != 1 {
		t.Errorf("per_pattern[email] = %d, want 1", rep.PerPattern["email"])
	}
	if rep.PerPattern["private_ipv4"] != 1 {
		t.Errorf("per_pattern[private_ipv4] = %d, want 1", rep.PerPattern["private_ipv4"])
	}
	if rep.PerPattern["github_token"] != 1 {
		t.Errorf("per_pattern[github_token] = %d, want 1", rep.PerPattern["github_token"])
	}
}
