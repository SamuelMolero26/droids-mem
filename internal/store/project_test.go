package store_test

import (
	"errors"
	"testing"

	"github.com/samuelmolero26/droids-mem/internal/store"
)

func TestProjectBinding(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	a := userRule("Database policy", "Use SQLite")
	a.TaskType = "billing"
	b := userRule("Database policy", "Use PostgreSQL")
	b.TaskType = "inventory"
	one, err := s.Save(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Save(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	// Rows saved before binding existed, or imported from a shared pool, open
	// for the first checkout with that name. A second repository is refused.
	for _, dir := range []string{"/first", "/first"} {
		if got, err := s.ResolveWorkspace(ctx, "billing", dir); err != nil || got != "billing" {
			t.Fatalf("existing project locked: %q, %v", got, err)
		}
	}
	if _, err := s.ResolveWorkspace(ctx, "billing", "/second"); !errors.Is(err, store.ErrProjectBoundElsewhere) {
		t.Fatalf("same-name repository: %v, want ErrProjectBoundElsewhere", err)
	}
	project := s.ForProject("billing")
	query := store.SearchRequest{Query: "database"}
	found, err := project.Search(ctx, query)
	if err != nil || len(found.Results) != 1 || found.Results[0].ID != one.ID {
		t.Fatalf("implicit search escaped project: %+v, %v", found, err)
	}
	query.AllProjects = true
	found, err = project.Search(ctx, query)
	if err != nil || len(found.Results) != 2 {
		t.Fatalf("explicit discovery: %+v, %v", found, err)
	}
	if m, err := project.Get(ctx, two.ID); err != nil || m != nil {
		t.Fatalf("foreign get: %+v, %v", m, err)
	}
	if m, err := s.GetRow(ctx, two.ID); err != nil || m.ExpandCount != 0 {
		t.Fatalf("foreign get changed telemetry: %+v, %v", m, err)
	}
	for _, id := range []string{one.ID, two.ID} {
		if rows, err := project.Neighbors(ctx, id, 0); err != nil || len(rows) != 0 {
			t.Fatalf("foreign connection: %+v, %v", rows, err)
		}
	}
	if _, err := project.Context(ctx, store.ContextRequest{TaskType: b.TaskType}); err == nil {
		t.Fatal("accepted a foreign context")
	}
	if _, err := project.Search(ctx, store.SearchRequest{Query: "database", TaskType: b.TaskType}); err == nil {
		t.Fatal("accepted a foreign project filter without explicit discovery")
	}
	if _, err := project.RecallIssues(ctx, b.TaskType, []string{"#266"}, nil, 1); err == nil {
		t.Fatal("accepted a foreign issue lookup")
	}
	if _, _, err := project.RecallEvidence(ctx, b.TaskType, []string{"database"}, []string{two.ID}); err == nil {
		t.Fatal("accepted foreign recall evidence")
	}
	b.SessionID, b.Force = one.SessionID, true
	if _, err := project.Save(ctx, b); err == nil {
		t.Fatal("accepted a foreign write with a local session ID")
	}
	a.Force, a.Supersedes, a.What = true, two.ID, "correction with a foreign target"
	if _, err := project.Save(ctx, a); err == nil {
		t.Error("force bypassed the foreign target check")
	}
	if got, err := s.GetRow(ctx, one.ID); err != nil || got.What == a.What {
		t.Fatalf("partial update before foreign target check: %+v, %v", got, err)
	}
	a.Force = false
	a.Title, a.Learned, a.Supersedes = "Other lesson", "Avoid network calls", two.ID
	if _, err := project.Save(ctx, a); err == nil {
		t.Fatal("accepted a mixed-project replacement")
	}
	if res, err := s.Counts(ctx); err != nil || res.Total != 2 {
		t.Fatalf("partially committed replacement: %+v, %v", res, err)
	}
}

// A checkout name that is not a slug still gets a project, and an agent that
// passes the name it sees on disk must not spend a call learning the slug.
func TestProjectBinding_NormalizesNames(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	for name, want := range map[string]string{
		"My App": "my-app", ".config": "config", "App (old)": "app-old",
		"my.app": "my.app", "droids_mem": "droids_mem", // valid names never change
		"日本語": "", "  ": "",
	} {
		got, err := s.ResolveWorkspace(ctx, name, "/repo/"+name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("ResolveWorkspace(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := s.ResolveWorkspace(ctx, "my-app", "/other"); !errors.Is(err, store.ErrProjectBoundElsewhere) {
		t.Errorf("my-app after My App: %v, want ErrProjectBoundElsewhere", err)
	}

	agent := s.ForProject("My App")
	rule := userRule("Database policy", "Use SQLite")
	rule.TaskType = "My App"
	saved, err := agent.Save(ctx, rule)
	if err != nil {
		t.Fatalf("save under the raw name: %v", err)
	}
	if m, err := s.GetRow(ctx, saved.ID); err != nil || m.TaskType != "my-app" {
		t.Fatalf("stored = %+v, %v; want task_type my-app", m, err)
	}
	if r, err := agent.Search(ctx, store.SearchRequest{Query: "database", TaskType: "My App"}); err != nil || len(r.Results) != 1 {
		t.Errorf("search under the raw name: %+v, %v", r, err)
	}
	if c, err := agent.Context(ctx, store.ContextRequest{TaskType: "My App"}); err != nil || len(c.UserRules) != 1 {
		t.Errorf("context under the raw name: %+v, %v", c, err)
	}

	// Normalizing must not blur two valid names, nor loosen operator saves.
	rule.TaskType = "my_app"
	if _, err := agent.Save(ctx, rule); err == nil {
		t.Error("accepted a different valid project")
	}
	rule.TaskType = "My App"
	if _, err := s.Save(ctx, rule); err == nil {
		t.Error("operator save accepted a non-slug")
	}
}
