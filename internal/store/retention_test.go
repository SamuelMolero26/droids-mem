package store_test

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
)

type recapRow struct {
	id, session string
	at          int64
	pinned      bool
	scope       string // default personal
	origin      string // default manual
	project     string // default go_style
	kind        string // default session_summary
}

// seedRecaps writes rows directly: Save stamps every row with the current second.
func seedRecaps(t *testing.T, db *sql.DB, rows []recapRow) {
	t.Helper()
	or := func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	}
	for _, r := range rows {
		if _, err := db.Exec(`
			INSERT INTO memories(id,session_id,task_type,kind,title,what,learned,fingerprint,created_at,updated_at,scope,origin,pinned)
			VALUES(?,?,?,?,?,'w','l',?,?,?,?,?,?)`,
			r.id, r.session, or(r.project, "go_style"), or(r.kind, "session_summary"), r.id, "fp_"+r.id,
			r.at, r.at, or(r.scope, "personal"), or(r.origin, "manual"), r.pinned); err != nil {
			t.Fatal(err)
		}
	}
}

// Deletion is permanent, so each rule that decides it is spelled out here. Every
// case saves one more recap, which is what triggers it.
func TestRetention_Ruleset(t *testing.T) {
	recaps := func(n int, change func(i int, r *recapRow)) []recapRow {
		rows := make([]recapRow, n)
		for i := range rows {
			rows[i] = recapRow{id: fmt.Sprintf("r%02d", i), session: fmt.Sprintf("s%02d", i), at: int64(100 + i)}
			if change != nil {
				change(i, &rows[i])
			}
		}
		return rows
	}
	for _, tc := range []struct {
		name string
		rows []recapRow
		gone []string
	}{
		{"30 recaps fit", recaps(29, nil), nil},
		{"past 30 the oldest goes", recaps(30, nil), []string{"r00"}},
		{"hand-saved and automatic recaps share one budget", recaps(30, func(i int, r *recapRow) {
			r.origin = []string{"auto", "manual"}[i%2]
		}), []string{"r00"}},
		{"a busy session loses its older recaps before a quiet one disappears", recaps(30, func(i int, r *recapRow) {
			if i >= 10 {
				r.session = "busy"
			}
		}), []string{"r10"}},
		{"a pinned recap stays and uses no slot", recaps(31, func(i int, r *recapRow) { r.pinned = i == 0 }), []string{"r01"}},
		{"recaps of the same second go in the order they were saved", recaps(30, func(_ int, r *recapRow) { r.at = 100 }), []string{"r00"}},
		{"shared recaps are neither counted nor deleted", append(recaps(30, nil), recaps(10, func(i int, r *recapRow) {
			r.id, r.scope, r.at = fmt.Sprintf("x%02d", i), "shared", int64(1+i%2*999)
		})...), []string{"r00"}},
		{"other projects are not touched", append(recaps(29, nil), recaps(40, func(i int, r *recapRow) {
			r.id, r.project = fmt.Sprintf("x%02d", i), "other"
		})...), nil},
		{"lessons and rules are never deleted", append(recaps(29, nil), recaps(40, func(i int, r *recapRow) {
			r.id, r.kind, r.at = fmt.Sprintf("x%02d", i), []string{"task_pattern", "user_rule", "error_resolution"}[i%3], 1
		})...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newTestStoreWithConn(t)
			seedRecaps(t, db, tc.rows)
			// Reading a recap is not a reason to keep or delete it.
			if _, err := s.Get(t.Context(), tc.rows[0].id); err != nil {
				t.Fatal(err)
			}
			saved := mustSave(t, s, recap("the newest")).ID
			var gone []string
			for _, r := range tc.rows {
				if !rowExists(t, db, r.id) {
					gone = append(gone, r.id)
				}
			}
			if !slices.Equal(gone, tc.gone) || !rowExists(t, db, saved) {
				t.Errorf("deleted %v, want %v; new recap kept: %t", gone, tc.gone, rowExists(t, db, saved))
			}
		})
	}
}
