package main_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// A blank filter usually comes from an unset shell variable. It must be refused,
// never read as "every project": with prune --apply that deletes other
// projects' memories.
func TestE2E_BlankFilterIsRefused(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	for _, project := range []string{"alpha", "beta"} {
		cli(t, dbPath, []int{0}, "save", "--task-type", project, "--kind", "task_pattern",
			"--title", project+" lesson", "--what", "context", "--learned", project+" falcon lenses")
	}

	for _, args := range [][]string{
		{"list", "--task-type", ""},
		{"list", "--task-type", "   "},
		{"list", "--kind", ""},
		{"search", "--query", "falcon", "--task-type", ""},
		{"search", "--query", "falcon", "--task-type", "   "},
		{"prune", "--kind", "task_pattern", "--task-type", "", "--apply"},
		{"prune", "--kind", "task_pattern", "--task-type", "   ", "--apply"},
		{"prune", "--task-type", "alpha", "--kind", "", "--apply"},
		{"prune", "--task-type", "alpha", "--id", "", "--apply"},
		{"prune", "--suggest-dupes", "--task-type", ""},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			cli(t, dbPath, []int{2}, args...)
		})
	}

	var got struct {
		Total int `json:"total"`
	}
	mustParseJSON(t, cli(t, dbPath, []int{0}, "list"), &got)
	if got.Total != 2 {
		t.Fatalf("memories after refused commands = %d, want 2", got.Total)
	}
}
