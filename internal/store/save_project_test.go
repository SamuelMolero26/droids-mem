package store_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestSave_ProjectIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, firstTitle, secondTitle string
	}{
		{"punctuation", "my.repo", "myrepo", "Database policy", "Database policy"},
		{"word order", "redis", "cache", "cache notes", "redis notes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			a := validReq()
			a.TaskType, a.Title = tc.first, tc.firstTitle
			one, err := s.Save(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.GetRow(ctx, one.ID)
			if err != nil {
				t.Fatal(err)
			}
			b := a
			b.TaskType, b.Title, b.What = tc.second, tc.secondTitle, "Second project"
			b.DryRun = true
			preview, err := s.Save(ctx, b)
			if err != nil || preview.Status != "saved" || preview.MatchedID != "" {
				t.Errorf("foreign preview match: %+v, %v", preview, err)
			}
			b.DryRun, b.Force = false, true
			two, err := s.Save(ctx, b)
			if err != nil || two.Status != "saved" || two.ID == one.ID {
				t.Errorf("foreign force match: %+v, %v", two, err)
			}
			after, err := s.GetRow(ctx, one.ID)
			if err != nil || after == nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("foreign row changed: before=%+v after=%+v err=%v", before, after, err)
			}
			b.What = "Second project correction"
			update, err := s.Save(ctx, b)
			if err != nil || update.Status != "updated" || update.ID != two.ID {
				t.Fatalf("local force: %+v, %v", update, err)
			}
			b.Force = false
			dup, err := s.Save(ctx, b)
			if err != nil || dup.Status != "skipped" || dup.MatchedID != two.ID {
				t.Fatalf("local duplicate: %+v, %v", dup, err)
			}
		})
	}
}

func TestProjectIsolation_RescrubAndExport(t *testing.T) {
	ctx := t.Context()
	export := func(first, second string) []byte {
		t.Helper()
		s := newTestStore(t)
		for _, project := range []string{first, second} {
			req := validReq()
			req.TaskType, req.Scope, req.AuthoredAt = project, "shared", 86400
			if r, err := s.Save(ctx, req); err != nil || r.Status != "saved" {
				t.Fatalf("seed %s: %+v, %v", project, r, err)
			}
		}
		if _, err := store.Migrate(ctx, s, true); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := s.ExportShared(ctx, &buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	forward := export("a.b", "ab")
	if bytes.Count(forward, []byte("\n")) != 2 || !bytes.Equal(forward, export("ab", "a.b")) {
		t.Fatalf("unstable or incomplete export: %s", forward)
	}
	peer := newTestStore(t)
	for _, want := range []store.ImportResult{{Imported: 2}, {Skipped: 2}} {
		if got, err := peer.ImportShared(ctx, bytes.NewReader(forward)); err != nil || got != want {
			t.Fatalf("import = %+v, %v; want %+v", got, err, want)
		}
	}
}
