package main_test

import (
	"path/filepath"
	"slices"
	"testing"
)

func seedPruneRows(t *testing.T, dbPath string) []string {
	t.Helper()
	rows := [][]string{
		{"--kind", "error_resolution", "--title", "Flaky integration test timeout alpha",
			"--what", "integration suite failed waiting for postgres container startup health probe",
			"--learned", "retry container health probe before failing the suite"},
		{"--kind", "error_resolution", "--title", "Flaky integration test timeout bravo",
			"--what", "integration suite failed waiting for postgres container network bridge race",
			"--learned", "retry container health probe before failing the suite"},
		{"--kind", "task_pattern", "--title", "CSV date normalization",
			"--what", "import fails when dates are not ISO-8601 formatted strings",
			"--learned", "normalize all dates to ISO-8601 before upload"},
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		args := append([]string{"save", "--task-type", "ci_builds"}, r...)
		var saved struct {
			ID string `json:"id"`
		}
		mustParseJSON(t, cli(t, dbPath, nil, args...), &saved)
		if saved.ID == "" {
			t.Fatalf("seed save returned no ID: %v", r)
		}
		ids = append(ids, saved.ID)
	}
	return ids
}

func TestE2E_Prune_DryRunExits10AndKeepsRows(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	seedPruneRows(t, dbPath)

	out := cli(t, dbPath, []int{10}, "prune", "--kind", "error_resolution")
	var resp struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}
	mustParseJSON(t, out, &resp)
	if resp.Status != "dry_run" || resp.Count != 2 {
		t.Fatalf("status/count = %q/%d, want dry_run/2", resp.Status, resp.Count)
	}

	// rows survived the dry run
	out = cli(t, dbPath, []int{10}, "prune", "--kind", "error_resolution")
	mustParseJSON(t, out, &resp)
	if resp.Count != 2 {
		t.Fatalf("dry run deleted rows: count = %d, want 2", resp.Count)
	}
}

func TestE2E_Prune_ApplyRequiresFilter(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DROIDS_MEM_HOME", dir)
	dbPath := filepath.Join(dir, "mem.db")
	ids := seedPruneRows(t, dbPath)

	assertRemaining := func(want []string) {
		t.Helper()
		var list struct {
			Total    int `json:"total"`
			Memories []struct {
				ID string `json:"id"`
			} `json:"memories"`
		}
		mustParseJSON(t, cli(t, dbPath, nil, "list"), &list)
		got := make([]string, 0, len(list.Memories))
		for _, row := range list.Memories {
			got = append(got, row.ID)
		}
		if list.Total != len(want) || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
			t.Fatalf("remaining IDs = %v (total %d), want %v", got, list.Total, want)
		}
	}

	_, stderr, code := runBinary(t, dbPath, "prune", "--apply")
	if code != 2 {
		t.Errorf("unfiltered apply exit = %d, want 2 (stderr: %s)", code, stderr)
	} else {
		var env struct {
			Code       string `json:"code"`
			Retryable  bool   `json:"retryable"`
			Suggestion string `json:"suggestion"`
		}
		mustParseJSON(t, []byte(stderr), &env)
		const suggestion = "pass --id, or at least one of --kind, --task-type, --older-than-days"
		if env.Code != "prune_unfiltered" || !env.Retryable || env.Suggestion != suggestion {
			t.Errorf("unfiltered apply error = %+v, want prune_unfiltered, retryable=true and suggestion %q", env, suggestion)
		}
	}
	assertRemaining(ids)

	out := cli(t, dbPath, nil, "prune", "--id", ids[0], "--apply")
	var resp struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}
	mustParseJSON(t, out, &resp)
	if resp.Status != "pruned" || resp.Count != 1 {
		t.Fatalf("status/count = %q/%d, want pruned/1", resp.Status, resp.Count)
	}

	assertRemaining(ids[1:]) // Includes the other error_resolution seed.
}

func TestE2E_Prune_SuggestDupes(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	seedPruneRows(t, dbPath)

	out := cli(t, dbPath, nil, "prune", "--suggest-dupes")
	var resp struct {
		Status      string  `json:"status"`
		Threshold   float64 `json:"threshold"`
		RowsScanned int     `json:"rows_scanned"`
		Clusters    []struct {
			SeedID  string `json:"seed_id"`
			Members []struct {
				ID    string  `json:"id"`
				Score float64 `json:"score"`
			} `json:"members"`
		} `json:"clusters"`
	}
	mustParseJSON(t, out, &resp)
	if resp.Status != "ok" || resp.RowsScanned != 3 {
		t.Fatalf("status/rows_scanned = %q/%d, want ok/3", resp.Status, resp.RowsScanned)
	}
	if len(resp.Clusters) != 1 {
		t.Fatalf("clusters = %d, want 1 (the two flaky-timeout rows)", len(resp.Clusters))
	}
	if got := len(resp.Clusters[0].Members); got != 2 {
		t.Fatalf("cluster members = %d, want 2", got)
	}
}

func TestE2E_Prune_SuggestDupesWithApplyExits2(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	cli(t, dbPath, []int{2}, "prune", "--suggest-dupes", "--apply")
}
