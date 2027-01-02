package main_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2E_Pin(t *testing.T) {
	work := t.TempDir()
	t.Setenv("DROIDS_MEM_DB", filepath.Join(work, "mem.db"))
	t.Setenv("DROIDS_MEM_HOME", work)
	run := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binaryPath, args...)
		cmd.Dir = work
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != code {
			t.Fatalf("%v: exit %d, want %d: %s", args, got, code, out)
		}
		return string(out)
	}
	var ids []string
	for i := range 6 {
		var saved struct{ ID string }
		mustParseJSON(t, []byte(run(0, "save", "--task-type", "rules", "--kind", "user_rule",
			"--title", fmt.Sprintf("Rule %d", i), "--what", "Policy", "--learned", fmt.Sprintf("Do thing %d.", i))), &saved)
		ids = append(ids, saved.ID)
	}
	for _, id := range ids[:5] {
		if out := run(0, "pin", id); !strings.Contains(out, `"status":"pinned"`) || !strings.Contains(out, id) {
			t.Errorf("pin: %s", out)
		}
	}
	if out := run(5, "pin", ids[5]); !strings.Contains(out, "pin_limit") || !strings.Contains(out, "Rule 0") {
		t.Errorf("a sixth pin must name the pins to choose from: %s", out)
	}
	run(3, "pin", "mem_missing")
	run(2, "unpin")
	run(0, "unpin", ids[1])
	if out := run(0, "pin"); strings.Count(out, `"id"`) != 4 || strings.Contains(out, ids[1]) {
		t.Errorf("list: %s", out)
	}
	if out := run(0, "get", "--id", ids[0]); !strings.Contains(out, `"pinned":true`) {
		t.Errorf("get hides the pin: %s", out)
	}
}
