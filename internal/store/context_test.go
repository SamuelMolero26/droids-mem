package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/samuelmolero26/droids-mem/internal/db"
	"github.com/samuelmolero26/droids-mem/internal/store"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- merged from context_test.go ---

func openProdDB(t *testing.T) (*sql.DB, error) {
	t.Helper()
	return db.Open()
}

func seedContextFixture(t *testing.T, s *store.Store) {
	t.Helper()
	memories := []store.SaveRequest{
		{
			TaskType: "crm_upload",
			Kind:     "session_summary",
			Title:    "Last run summary",
			What:     "Ran CRM upload for client A",
			Learned:  "Import completed, blank company rows need review",
			Tags:     "crm summary",
		},
		{
			TaskType: "crm_upload",
			Kind:     "error_resolution",
			Title:    "HubSpot phone field mapping",
			What:     "Upload failed because target field was phone_number",
			Learned:  "Map Phone Number to phone",
			Tags:     "hubspot phone",
		},
		{
			TaskType: "crm_upload",
			Kind:     "user_rule",
			Title:    "Company name abbreviation",
			What:     "User corrected company field format",
			Learned:  "Always abbreviate Company as Co.",
			Tags:     "company abbreviation",
		},
		{
			TaskType: "crm_upload",
			Kind:     "task_pattern",
			Title:    "CSV date normalization",
			What:     "Import fails when dates are not ISO-8601",
			Learned:  "Normalize all dates to ISO-8601 before upload",
			Tags:     "csv dates",
		},
	}
	for _, m := range memories {
		if _, err := s.Save(context.Background(), m); err != nil {
			t.Fatalf("seed context fixture: %v", err)
		}
	}
}

func TestContext_ReturnsLastSession(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if resp.LastSession == nil {
		t.Fatal("expected last_session, got nil")
	}
	if resp.LastSession.Kind != "session_summary" {
		t.Errorf("expected kind session_summary, got %q", resp.LastSession.Kind)
	}
	if resp.LastSession.Tier != "always" {
		t.Errorf("last_session tier = %q, want always", resp.LastSession.Tier)
	}
}

// TestContext_QueryWithSpecialChars is the direct regression for the reported
// crash: a raw user prompt carrying a comma reached the browse-tier MATCH and
// produced `fts5: syntax error near ","`, so mem_context returned isError and the
// agent saw "no parseable payload". phraseFTSQuery now quotes every token; the
// call must succeed and still surface the browse tier.
func TestContext_QueryWithSpecialChars(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)

	queries := []string{
		"Research costs, OpenAI vs Anthropic", // the original comma crash
		"map phone: field (hubspot)",          // colon + parens
		"phone OR mapping NOT csv",            // operator keywords as literals
	}
	for _, q := range queries {
		resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: q})
		if err != nil {
			t.Errorf("Context query %q errored (should parse): %v", q, err)
			continue
		}
		if resp == nil {
			t.Errorf("Context query %q returned nil response", q)
		}
	}
}

func TestContext_UserRulesAlwaysIncluded(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.UserRules) == 0 {
		t.Fatal("expected user_rules in always tier, got empty")
	}
	for _, m := range resp.UserRules {
		if m.Kind != "user_rule" {
			t.Errorf("user_rules contains kind %q, want only user_rule", m.Kind)
		}
		if m.Tier != "always" {
			t.Errorf("user_rule tier = %q, want always", m.Tier)
		}
		if m.Learned == "" {
			t.Error("user_rule must include full Learned body in always tier")
		}
	}
}

func TestContext_BrowseTierIsSnippetOnly(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: "phone mapping csv"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.Browse) == 0 {
		t.Fatal("expected browse memories, got empty")
	}
	for _, m := range resp.Browse {
		if m.Tier != "browse" {
			t.Errorf("browse memory tier = %q, want browse", m.Tier)
		}
		if m.Learned != "" {
			t.Errorf("browse memory must NOT include Learned body (only Snippet), got %q", m.Learned)
		}
		if m.Kind == "session_summary" {
			t.Errorf("browse tier must not contain session_summary")
		}
		if m.Kind == "user_rule" {
			// rule stubs (ADR-0011) are title-only — no snippet
			if m.Snippet != "" {
				t.Errorf("rule stub must not have snippet, got %q", m.Snippet)
			}
		} else if m.Snippet == "" {
			t.Error("browse memory must have snippet")
		}
	}
}

func TestContext_UserRuleOverflowStubs(t *testing.T) {
	s := newTestStore(t)
	rules := []struct{ title, learned string }{
		{"Company name abbreviation", "Always abbreviate Company as Co."},
		{"Phone formatting", "Strip non-digits before upload to HubSpot"},
		{"Date column handling", "Reject ambiguous DD/MM dates, ask the user"},
		{"Duplicate contact policy", "Merge by email, never by name alone"},
		{"Currency normalization", "Convert all amounts to USD with daily rate"},
		{"Empty field default", "Leave blank rather than inventing placeholder data"},
		{"Owner assignment", "New contacts default to the regional sales owner"},
	}
	for _, r := range rules {
		if _, err := s.Save(context.Background(), store.SaveRequest{
			TaskType: "crm_upload",
			Kind:     "user_rule",
			Title:    r.title,
			What:     "User corrected behaviour: " + r.learned,
			Learned:  r.learned,
		}); err != nil {
			t.Fatalf("seed rule %q: %v", r.title, err)
		}
	}

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if resp.UserRulesTotal != len(rules) {
		t.Errorf("user_rules_total = %d, want %d", resp.UserRulesTotal, len(rules))
	}
	if len(resp.UserRules) != 5 {
		t.Fatalf("always-tier rules = %d, want 5", len(resp.UserRules))
	}
	var stubs []store.ContextMemory
	for _, m := range resp.Browse {
		if m.Kind == "user_rule" {
			stubs = append(stubs, m)
		}
	}
	if len(stubs) != len(rules)-5 {
		t.Fatalf("rule stubs in browse = %d, want %d", len(stubs), len(rules)-5)
	}
	for _, st := range stubs {
		if st.Tier != "browse" {
			t.Errorf("stub tier = %q, want browse", st.Tier)
		}
		if st.Title == "" || st.ID == "" {
			t.Error("stub must carry id + title")
		}
		if st.Learned != "" || st.Snippet != "" {
			t.Errorf("stub must be title-only, got learned=%q snippet=%q", st.Learned, st.Snippet)
		}
	}
	// no rule may appear in both tiers
	seen := map[string]bool{}
	for _, m := range resp.UserRules {
		seen[m.ID] = true
	}
	for _, st := range stubs {
		if seen[st.ID] {
			t.Errorf("rule %s appears in both always tier and browse stubs", st.ID)
		}
	}
}

func TestContext_NoCrossTaskContamination(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)
	s.Save(context.Background(), store.SaveRequest{
		TaskType: "email_sync",
		Kind:     "error_resolution",
		Title:    "SMTP auth failure",
		What:     "535 error",
		Learned:  "use app password",
		Tags:     "smtp auth",
	})

	resp, _ := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: "upload phone"})
	for _, m := range resp.Browse {
		if m.Title == "SMTP auth failure" {
			t.Error("email_sync memory leaked into crm_upload browse tier")
		}
	}
	for _, m := range resp.UserRules {
		if m.Title == "SMTP auth failure" {
			t.Error("email_sync memory leaked into crm_upload user_rules")
		}
	}
}

// recencySeed describes one browse-kind memory to seed with a deterministic
// created_at offset (now - ageSeconds) so recency order is testable. Bodies
// must be dissimilar: near-identical text trips the Layer 2 near-duplicate
// gate and the later saves are skipped.
type recencySeed struct {
	kind, title, what, learned string
	ageSeconds                 int64
}

// seedRecencyFixture saves the given seeds under taskType and rewrites each
// created_at to now-ageSeconds. Setting the same ageSeconds on every seed
// forces a tie, which is what the id DESC tiebreak tests need.
func seedRecencyFixture(t *testing.T, s *store.Store, conn *sql.DB, taskType string, seeds []recencySeed) {
	t.Helper()
	now := time.Now().Unix()
	for _, sd := range seeds {
		resp, err := s.Save(context.Background(), store.SaveRequest{
			TaskType: taskType, Kind: sd.kind,
			Title: sd.title, What: sd.what, Learned: sd.learned,
		})
		if err != nil {
			t.Fatalf("seed save %q: %v", sd.title, err)
		}
		if resp.ID == "" {
			t.Fatalf("seed %q was deduped away; make the fixture bodies more distinct", sd.title)
		}
		// created_at only moves backwards: CHECK(updated_at >= created_at).
		if _, err := conn.Exec(`UPDATE memories SET created_at = ? WHERE id = ?`, now-sd.ageSeconds, resp.ID); err != nil {
			t.Fatalf("seed created_at %q: %v", sd.title, err)
		}
	}
}

// TestContext_PunctuationOnlyQueryFallsBackToRecency is the [GUARD] for the
// second half of the issue #76 contract: ContextRequest.Query documents that an
// "absent or punctuation-only" query ranks the browse tier by recency.
//
// Absent was covered; punctuation-only was not, and it did not hold.
// phraseFTSQuery splits on strings.Fields, so ",,, ::: ---" became the
// non-empty MATCH expression `","" OR ":::" OR "---"`. That is not empty, so
// the FTS branch ran — and since FTS5's tokenizer emits no tokens for pure
// punctuation, the phrases matched nothing and the browse tier came back empty.
// The exact issue #76 symptom, reached by a different route.
func TestContext_PunctuationOnlyQueryFallsBackToRecency(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	const taskType = "ledger_reconcile"

	seedRecencyFixture(t, s, conn, taskType, []recencySeed{
		{"task_pattern", "Retry budget exhausted on webhook delivery",
			"Third-party endpoint returned 503 for eleven minutes straight",
			"Cap retries at five and shed the overflow to a dead-letter queue", 300},
		{"error_resolution", "Partial write left orphaned rows",
			"Crash between the two statements stranded child records",
			"Wrap both statements in one transaction and let the FK cascade", 150},
	})

	for _, q := range []string{",,, ::: ---", "...", "?!", "   ,   "} {
		resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: taskType, Query: q})
		if err != nil {
			t.Fatalf("Context(query=%q): %v", q, err)
		}
		if len(resp.Browse) != 2 {
			t.Errorf("query %q: browse tier = %d rows, want 2 (recency fallback)", q, len(resp.Browse))
		}
	}

	// A query with real tokens must still take the FTS branch; the fallback is
	// for queries with nothing to match on, not a blanket disable.
	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: taskType, Query: "webhook delivery"})
	if err != nil {
		t.Fatalf("Context(real query): %v", err)
	}
	if len(resp.Browse) == 0 {
		t.Fatal("real query returned an empty browse tier")
	}
	if resp.Browse[0].Title != "Retry budget exhausted on webhook delivery" {
		t.Errorf("real query ranked by relevance = %q, want the webhook row first", resp.Browse[0].Title)
	}
}

// TestContext_NoQueryFillsBrowseTierByRecency is the [GUARD] for issue #76:
// with no Query the browse tier ranks by recency instead of substituting the
// task_type into `memories_fts MATCH`. The slug shares no token with any
// seeded body, so a returned row proves the MATCH is gone rather than
// accidentally satisfied.
func TestContext_NoQueryFillsBrowseTierByRecency(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	const taskType = "ledger_reconcile"

	seedRecencyFixture(t, s, conn, taskType, []recencySeed{
		{"task_pattern", "Retry budget exhausted on webhook delivery",
			"Third-party endpoint returned 503 for eleven minutes straight",
			"Cap retries at five and shed the overflow to a dead-letter queue", 300},
		{"task_pattern", "Batch window collapses under midnight load",
			"Scheduled job overlapped the nightly export and starved connections",
			"Stagger the cron by ninety seconds so the export drains first", 200},
		{"task_pattern", "Vendor clock skew breaks event ordering",
			"Upstream timestamps drifted four seconds ahead of ours",
			"Sort by ingestion sequence, never by the supplied timestamp", 100},
		{"error_resolution", "Partial write left orphaned rows",
			"Crash between the two statements stranded child records",
			"Wrap both statements in one transaction and let the FK cascade", 150},
	})

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: taskType})
	if err != nil {
		t.Fatalf("Context without query: %v", err)
	}

	// fetchBrowseTier concatenates error_resolution then task_pattern; assert
	// recency within each kind rather than across the whole slice.
	want := map[string][]string{
		"error_resolution": {"Partial write left orphaned rows"},
		"task_pattern": {
			"Vendor clock skew breaks event ordering",    // 100s old
			"Batch window collapses under midnight load", // 200s old
			"Retry budget exhausted on webhook delivery", // 300s old
		},
	}
	got := map[string][]string{}
	for _, m := range resp.Browse {
		got[m.Kind] = append(got[m.Kind], m.Title)
	}
	if len(resp.Browse) != 4 {
		t.Fatalf("browse tier = %d rows %v, want all 4 seeded rows", len(resp.Browse), got)
	}
	for kind, w := range want {
		if len(got[kind]) != len(w) {
			t.Errorf("%s = %d rows %v, want %d %v", kind, len(got[kind]), got[kind], len(w), w)
			continue
		}
		for i := range w {
			if got[kind][i] != w[i] {
				t.Errorf("%s[%d] = %q, want %q (newest first)", kind, i, got[kind][i], w[i])
			}
		}
	}
}

// TestContext_NoQueryTiebreakIsTotal is the [GUARD] for the `id DESC` second
// sort key in fetchBrowseKindConn's recency branch (ADR-0032).
//
// A session-end rollup saves several Memories inside the same second, so
// created_at ties are routine. Solely ordering by created_at DESC leaves the
// tied group to scan/rowid order — an accident, not an order. The `id` tiebreak
// (durable ULIDs, lexicographically sortable) makes the sort total so the same
// corpus returns the same bundle on every call.
//
// Every seed is forced to the same ageSeconds, so all five created_at values
// tie. The browse tier must come back strictly id DESC — any resurrection of a
// rowid-order regression breaks the strictly-greater assertion, not a mere
// order-equality check that SQLite's stable scan would satisfy either way.
func TestContext_NoQueryTiebreakIsTotal(t *testing.T) {
	s, conn := newTestStoreWithConn(t)
	const taskType = "ledger_reconcile"

	// Same ageSeconds -> identical created_at across all five rows.
	seedRecencyFixture(t, s, conn, taskType, []recencySeed{
		{"task_pattern", "Retry budget exhausted on webhook delivery",
			"Third-party endpoint returned 503 for eleven minutes straight",
			"Cap retries at five and shed the overflow to a dead-letter queue", 100},
		{"task_pattern", "Batch window collapses under midnight load",
			"Scheduled job overlapped the nightly export and starved connections",
			"Stagger the cron by ninety seconds so the export drains first", 100},
		{"task_pattern", "Vendor clock skew breaks event ordering",
			"Upstream timestamps drifted four seconds ahead of ours",
			"Sort by ingestion sequence, never by the supplied timestamp", 100},
		{"task_pattern", "Partial write left orphaned rows",
			"Crash between the two statements stranded child records",
			"Wrap both statements in one transaction and let the FK cascade", 100},
		{"task_pattern", "Connection pool starves under fan-out load",
			"Concurrent graph fan-out exhausted the pool and stalled callers",
			"Size the pool by fan-out breadth, not by steady-state concurrency", 100},
	})

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: taskType})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.Browse) != 5 {
		t.Fatalf("browse = %d rows, want all 5 tied seeds", len(resp.Browse))
	}
	for i := 1; i < len(resp.Browse); i++ {
		if resp.Browse[i-1].ID <= resp.Browse[i].ID {
			t.Errorf("browse not strictly id DESC at %d: %q <= %q",
				i, resp.Browse[i-1].ID, resp.Browse[i].ID)
		}
	}
}

// TestContext_ConcurrentWritesNoCorruption stresses Context() against
// concurrent writers. With BEGIN DEFERRED wrapping the 4 reads on a
// dedicated conn (and SetMaxOpenConns(1) serializing the pool), every
// Context response must be internally consistent — no errors, no missing
// always-tier rows, no partial reads. Pre-fix, the 3 selects on the pool
// could interleave with writer commits and produce inconsistent bundles.
func TestContext_ConcurrentWritesNoCorruption(t *testing.T) {
	// Concurrent goroutines need a shared backing DB; `:memory:` per-conn
	// gives each pool conn its own database. Use a tempfile + the
	// production db.Open() path so SetMaxOpenConns(1) and PRAGMAs apply.
	dir := t.TempDir()
	t.Setenv("DROIDS_MEM_DB", dir+"/mem.db")
	conn, err := openProdDB(t)
	if err != nil {
		t.Fatalf("open prod db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	s := store.New(conn)
	seedContextFixture(t, s)

	const (
		readers = 8
		writers = 4
		iters   = 50
	)
	var wg sync.WaitGroup
	errs := make(chan error, readers*iters+writers*iters)

	for range readers {
		wg.Go(func() {
			for range iters {
				resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: "phone csv"})
				if err != nil {
					errs <- err
					return
				}
				// invariant: user_rules + last_session always populated (seed has both)
				if resp.LastSession == nil {
					errs <- &snapshotErr{"last_session disappeared mid-snapshot"}
					return
				}
				if len(resp.UserRules) == 0 {
					errs <- &snapshotErr{"user_rules empty mid-snapshot"}
					return
				}
			}
		})
	}

	for id := range writers {
		wg.Go(func() {
			for i := range iters {
				// distinct content per iter to avoid Layer 1/2 dedupe
				req := store.SaveRequest{
					TaskType: "crm_upload",
					Kind:     "error_resolution",
					Title:    "concurrent write " + string(rune('A'+id)),
					What:     "iteration body " + string(rune('a'+i%26)),
					Learned:  "lesson " + string(rune('a'+i%26)) + string(rune('a'+id)),
					Force:    true,
				}
				if _, err := s.Save(context.Background(), req); err != nil {
					errs <- err
					return
				}
			}
		})
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent stress: %v", err)
	}
}

type snapshotErr struct{ msg string }

func (e *snapshotErr) Error() string { return e.msg }

// --- merged from context_mode_test.go ---

// Distinct vocabulary per row so neither the Fingerprint nor the Jaccard
// near-duplicate layer collapses the seed set (similar phrasing would silently
// drop rows and break the count assertions).
var ruleSeeds = []struct{ title, learned string }{
	{"Company abbreviation", "Abbreviate Company as Co in every export"},
	{"Phone formatting", "Strip non-digit characters before HubSpot upload"},
	{"Date column handling", "Reject ambiguous DD slash MM dates and ask the user"},
	{"Duplicate contact policy", "Merge contacts by email never by name alone"},
	{"Currency normalization", "Convert all monetary amounts to USD daily rate"},
	{"Empty field default", "Leave blanks empty rather than inventing placeholders"},
	{"Owner assignment", "Route new leads to the regional sales representative"},
	{"Timezone policy", "Persist every timestamp in UTC and render locally"},
}

var errorSeeds = []struct{ title, what, learned string }{
	{"Phone field mapping failed", "Upload rejected because phone_number target column was missing", "Map the Phone Number header to phone before sending"},
	{"CSV encoding mismatch", "Import aborted on a latin1 byte inside a UTF8 file", "Transcode the file to UTF8 before the upload step"},
	{"Rate limit exceeded", "HubSpot returned 429 after a burst of inserts", "Throttle batches to under one hundred records per second"},
	{"Duplicate email collision", "Insert failed on an existing contact email", "Switch to upsert keyed on the email property"},
	{"Timezone offset drift", "Appointment times landed an hour early after import", "Normalize all datetimes to UTC before mapping"},
	{"Missing required owner", "Records bounced for an absent owner identifier", "Backfill the regional owner id during transform"},
	{"Currency symbol parse", "Amounts with euro symbols imported as zero", "Strip currency glyphs and store a numeric value"},
	{"Truncated company name", "Long company names were silently cut at forty chars", "Validate length and split into a secondary field"},
}

func seedRules(t *testing.T, s *store.Store, n int) {
	t.Helper()
	if n > len(ruleSeeds) {
		t.Fatalf("seedRules: n=%d exceeds fixture size %d", n, len(ruleSeeds))
	}
	for i := range n {
		if _, err := s.Save(context.Background(), store.SaveRequest{
			TaskType: "crm_upload",
			Kind:     "user_rule",
			Title:    ruleSeeds[i].title,
			What:     "User correction: " + ruleSeeds[i].learned,
			Learned:  ruleSeeds[i].learned,
		}); err != nil {
			t.Fatalf("seed rule %d: %v", i, err)
		}
	}
}

func seedErrors(t *testing.T, s *store.Store, n int) {
	t.Helper()
	if n > len(errorSeeds) {
		t.Fatalf("seedErrors: n=%d exceeds fixture size %d", n, len(errorSeeds))
	}
	for i := range n {
		if _, err := s.Save(context.Background(), store.SaveRequest{
			TaskType: "crm_upload",
			Kind:     "error_resolution",
			Title:    errorSeeds[i].title,
			What:     errorSeeds[i].what,
			Learned:  errorSeeds[i].learned,
		}); err != nil {
			t.Fatalf("seed error %d: %v", i, err)
		}
	}
}

func TestContext_DefaultModeMatchesOrient(t *testing.T) {
	s := newTestStore(t)
	seedContextFixture(t, s)

	bare, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: "phone csv"})
	if err != nil {
		t.Fatalf("bare Context: %v", err)
	}
	orient, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Query: "phone csv", Mode: store.ModeOrient})
	if err != nil {
		t.Fatalf("orient Context: %v", err)
	}
	if len(bare.Browse) != len(orient.Browse) || len(bare.UserRules) != len(orient.UserRules) {
		t.Errorf("empty mode diverges from orient: bare=%d/%d orient=%d/%d",
			len(bare.Browse), len(bare.UserRules), len(orient.Browse), len(orient.UserRules))
	}
}

func TestContext_RefreshOmitsBrowseAndStubs(t *testing.T) {
	s := newTestStore(t)
	seedRules(t, s, 7)
	seedErrors(t, s, 3)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: store.ModeRefresh})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.Browse) != 0 {
		t.Errorf("refresh Browse = %d items, want 0", len(resp.Browse))
	}
	if len(resp.UserRules) != 5 {
		t.Errorf("refresh always-tier rules = %d, want 5", len(resp.UserRules))
	}
	if resp.UserRulesTotal != 7 {
		t.Errorf("refresh user_rules_total = %d, want 7 (count stays accurate)", resp.UserRulesTotal)
	}
}

func TestContext_DeepExpandsAllRulesFull(t *testing.T) {
	s := newTestStore(t)
	seedRules(t, s, 7)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: store.ModeDeep})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.UserRules) != 7 {
		t.Fatalf("deep always-tier rules = %d, want all 7", len(resp.UserRules))
	}
	for _, m := range resp.UserRules {
		if m.Tier != "always" || m.Learned == "" {
			t.Errorf("deep rule must be always-tier full body, got tier=%q learned=%q", m.Tier, m.Learned)
		}
	}
	for _, m := range resp.Browse {
		if m.Kind == "user_rule" {
			t.Errorf("deep mode must not produce rule stubs, found %s", m.ID)
		}
	}
}

func TestContext_DeepBrowseHasFullBodies(t *testing.T) {
	s := newTestStore(t)
	seedErrors(t, s, 3)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: store.ModeDeep, Query: "phone csv rate duplicate timezone owner currency company"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	if len(resp.Browse) == 0 {
		t.Fatal("expected deep browse items, got none")
	}
	for _, m := range resp.Browse {
		if m.Tier != "browse" {
			t.Errorf("deep browse tier = %q, want browse", m.Tier)
		}
		if m.What == "" || m.Learned == "" {
			t.Errorf("deep browse item must carry full what+learned, got what=%q learned=%q", m.What, m.Learned)
		}
		if m.Snippet != "" {
			t.Errorf("deep browse item must not carry snippet, got %q", m.Snippet)
		}
	}
}

func TestContext_DeepBrowseRespectsTighterLimit(t *testing.T) {
	s := newTestStore(t)
	seedErrors(t, s, 8) // more than deepErrorLimit (5)

	resp, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: store.ModeDeep, Query: "phone csv rate duplicate timezone owner currency company"})
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	var errCount int
	for _, m := range resp.Browse {
		if m.Kind == "error_resolution" {
			errCount++
		}
	}
	if errCount > 5 {
		t.Errorf("deep error browse items = %d, want ≤5 (deepErrorLimit)", errCount)
	}
}

func TestContext_InvalidModeRejected(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: "bogus"})
	ve := mustValidationError(t, err)
	const message = "must be one of: orient, deep, refresh"
	const suggestion = "use --mode orient, deep, or refresh"
	if ve.Code != "" || ve.Field != "mode" || ve.Message != message || !ve.Retryable || ve.Suggestion != suggestion {
		t.Errorf("code=%q field=%q message=%q retryable=%t suggestion=%q; want empty code, mode, %q, true, %q",
			ve.Code, ve.Field, ve.Message, ve.Retryable, ve.Suggestion, message, suggestion)
	}
}

func TestContext_RefreshRejectsQuery(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Context(context.Background(), store.ContextRequest{TaskType: "crm_upload", Mode: store.ModeRefresh, Query: "phone"})
	ve := mustValidationError(t, err)
	const message = "query has no effect in refresh mode"
	const suggestion = "drop --query, or switch to --mode orient or deep for ranked browse"
	if ve.Code != "" || ve.Field != "query" || ve.Message != message || !ve.Retryable || ve.Suggestion != suggestion {
		t.Errorf("code=%q field=%q message=%q retryable=%t suggestion=%q; want empty code, query, %q, true, %q",
			ve.Code, ve.Field, ve.Message, ve.Retryable, ve.Suggestion, message, suggestion)
	}
}

// Rules beyond the newest 5 bodies and 10 titles are counted, not listed, so
// they cannot push lessons out of the bundle.
func TestContext_CapsRuleTitlesSoLessonsSurvive(t *testing.T) {
	s := newTestStore(t)
	for i := range 40 {
		req := userRule(fmt.Sprintf("Policy %02d", i), fmt.Sprintf("Owners%02d review module%02d before release%02d", i, i, i))
		if _, err := s.Save(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.Context(t.Context(), store.ContextRequest{TaskType: userRule("", "").TaskType})
	if err != nil {
		t.Fatal(err)
	}
	listed := len(c.UserRules)
	for _, m := range c.Browse {
		if m.Kind == "user_rule" {
			listed++
		}
	}
	if len(c.UserRules) != 5 || listed != 15 || c.UserRulesTotal != 40 || c.OmittedByKind["user_rule"] != 25 {
		t.Fatalf("full=%d listed=%d total=%d omitted=%v", len(c.UserRules), listed, c.UserRulesTotal, c.OmittedByKind)
	}
}

// --- merged from context_budget_test.go ---

func seedBudgetRules(t *testing.T, s *store.Store, taskType string, count, learnedSize int) {
	t.Helper()
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatalf("begin seed transaction: %v", err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO memories
			(id, session_id, task_type, kind, title, what, learned, tags, fingerprint,
			 created_at, updated_at, scope, scrub_pattern_version, origin, authored_at)
		VALUES (?, ?, ?, 'user_rule', ?, ?, ?, '', ?, ?, ?, 'personal', 1, 'manual', ?)
	`)
	if err != nil {
		t.Fatalf("prepare seed: %v", err)
	}
	defer stmt.Close()

	now := time.Now().Unix()
	for i := range count {
		id := fmt.Sprintf("mem_%026d", i)
		title := fmt.Sprintf("Budget rule %05d", i)
		what := fmt.Sprintf("Context for budget rule %05d", i)
		learned := fmt.Sprintf("%05d%s", i, strings.Repeat("<", learnedSize))
		fingerprint := fmt.Sprintf("%064x", i+1)
		if _, err := stmt.Exec(
			id,
			"sess_budget",
			taskType,
			title,
			what,
			learned,
			fingerprint,
			now,
			now,
			now,
		); err != nil {
			t.Fatalf("seed rule %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("close seed statement: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed transaction: %v", err)
	}
}

func TestContext_EncodedPayloadStaysBoundedAcrossModes(t *testing.T) {
	s := newTestStore(t)
	seedBudgetRules(t, s, "escaped_budget", 36, 3500)

	for _, mode := range []store.ContextMode{store.ModeOrient, store.ModeDeep, store.ModeRefresh} {
		t.Run(string(mode), func(t *testing.T) {
			resp, err := s.Context(context.Background(), store.ContextRequest{
				TaskType: "escaped_budget",
				Mode:     mode,
			})
			if err != nil {
				t.Fatalf("Context: %v", err)
			}
			encoded, err := json.Marshal(resp)
			if err != nil {
				t.Fatalf("marshal response: %v", err)
			}
			if len(encoded) > store.MaxContextPayloadBytes {
				t.Fatalf("encoded response = %d bytes, want <= %d", len(encoded), store.MaxContextPayloadBytes)
			}
			if resp.StubbedCount == 0 {
				t.Fatal("escaped bodies should force at least one returned stub")
			}
			if resp.Reason != "encoded_response_budget" {
				t.Errorf("reason = %q, want the budget named", resp.Reason)
			}
			if resp.UserRulesTotal != 36 {
				t.Errorf("user_rules_total = %d, want 36", resp.UserRulesTotal)
			}
		})
	}
}

func TestContext_HardOmissionsAreExactAndDeterministic(t *testing.T) {
	s := newTestStore(t)
	seedBudgetRules(t, s, "omission_budget", 5000, 100)

	first, err := s.Context(context.Background(), store.ContextRequest{
		TaskType: "omission_budget",
		Mode:     store.ModeDeep,
	})
	if err != nil {
		t.Fatalf("first Context: %v", err)
	}
	second, err := s.Context(context.Background(), store.ContextRequest{
		TaskType: "omission_budget",
		Mode:     store.ModeDeep,
	})
	if err != nil {
		t.Fatalf("second Context: %v", err)
	}

	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal first response: %v", err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatalf("marshal second response: %v", err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatal("repeated calls selected different context")
	}
	if len(firstJSON) > store.MaxContextPayloadBytes {
		t.Fatalf("encoded response = %d bytes, want <= %d", len(firstJSON), store.MaxContextPayloadBytes)
	}
	if first.OmittedCount == 0 {
		t.Fatalf("omission metadata missing: %+v", first)
	}
	if got := first.OmittedByKind["user_rule"]; got != first.OmittedCount {
		t.Errorf("user_rule omissions = %d, want omitted_count %d", got, first.OmittedCount)
	}
	if len(first.UserRules)+first.OmittedCount != first.UserRulesTotal {
		t.Errorf("returned + omitted = %d, want total %d", len(first.UserRules)+first.OmittedCount, first.UserRulesTotal)
	}
	if first.UserRulesTotal != 5000 {
		t.Errorf("user_rules_total = %d, want 5000", first.UserRulesTotal)
	}
}
