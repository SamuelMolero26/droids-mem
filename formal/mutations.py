"""Run the recall guards against one deliberate defect at a time, outside the checkout."""

import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


VERIFY = [sys.executable, "formal/verify.py"]


def reject(root, file, before, after, reason, test=None, *, regenerate=False):
    path = root / file
    source = path.read_text()
    if source.count(before) != 1:
        raise SystemExit(f"Expected exactly one mutation site in {file}: {before}")
    path.write_text(source.replace(before, after))
    env = os.environ.copy()
    if regenerate:
        env["EVAL_WRITE_REPORT"] = "1"
    command = VERIFY
    if test:
        command = ["go", "test", "-count=1", "-tags", "lean_conformance",
                   "-run", f"^{test}$", f"./{path.parent.relative_to(root)}"]
    result = subprocess.run(command, cwd=root, env=env, text=True,
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    path.write_text(source)
    if regenerate:
        shutil.copyfile("eval/RESULTS.md", root / "eval/RESULTS.md")
    if (result.returncode == 0 or reason not in result.stdout
            or (test and f"--- FAIL: {test} " not in result.stdout)):
        print(result.stdout)
        raise SystemExit(f"Expected rejection for {file}: {before} -> {after} ({reason})")
    # No "file.go:" shape: setup-go's problem matcher would annotate it as an error.
    print(f"Detected mutation in {file} ({before} -> {after})")


def check(root):
    for name in ("go.mod", "go.sum"):
        shutil.copyfile(name, root / name)
    for name in ("cmd", "internal", "formal", "eval"):
        shutil.copytree(name, root / name)
    os.environ.update(DROIDS_MEM_HOME=str(root / "state"), DROIDS_MEM_DB=str(root / "test.db"))
    os.environ.pop("EVAL_WRITE_REPORT", None)
    os.environ.pop("DROIDS_MEM_E2E_BIN", None)
    # Don't count a broken baseline or an unrelated build failure as a detected mutation.
    subprocess.run(VERIFY, cwd=root, check=True)

    hook = "cmd/droids-mem/session_recall.go"
    reject(root, hook, "projectSize/5 {", "projectSize/4 {",
           ", Lean ", "TestRecall_LeanGate")
    reject(root, "internal/store/search.go", "defaultSearchLimit = 5", "defaultSearchLimit = 1",
           "total/page size", "TestSearch_LeanPagination")
    reject(root, hook, "len(ranked) == relevancePullLimit", "len(ranked) == 4",
           "magnitude,eligible", "TestRecall_LeanSelection")
    reject(root, hook, "recallScoreRate = 0.75", "recallScoreRate = 0.50",
           "magnitude,eligible", "TestRecall_LeanSelection")
    # Float64 multiplication rounds across the exact cutoff on boundary cases.
    reject(root, hook, "meetsRelativeRate(ranked[0].Score, hit.Score)",
           "-hit.Score >= -ranked[0].Score*recallScoreRate",
           "magnitude,eligible", "TestRecall_LeanSelection")
    reject(root, hook, "if !injected[hit.ID] {", "if true {",
           "recall for", "TestHookRecallTaskEvidence")
    reject(root, "internal/store/eval_engine_test.go", "pr.DefaultRank = defRank",
           "pr.DefaultRank = rank", "fixture no longer distinguishes", "TestSearch_LeanDefaultMetrics")
    reject(root, "internal/store/recall_benchmark_test.go",
           "def, err := s.Search(ctx, store.SearchRequest{Query: q.query, TaskType: q.taskType})",
           "def, err := s.Search(ctx, store.SearchRequest{Query: q.query, TaskType: q.taskType, Limit: 1})",
           "REGRESSION: load: scoped default mem_search recall@5", "TestRecallBenchmark", regenerate=True)
    reject(root, "internal/store/search_lean_test.go", "func TestSearch_LeanReranking",
           "func TestRenamed", "missing passes: ['TestSearch_LeanReranking']")
    reject(root, "cmd/droids-mem/formal_recall_gate_test.go", "var palette []store.RecallTermMatch",
           't.Skip("mutation"); var palette []store.RecallTermMatch', "skipped tests: ['TestRecall_LeanGate']")
    reject(root, "formal/lean/SearchLimit.lean", "def normalizeLimit",
           "axiom unchecked : False\ndef normalizeLimit", "unapproved axiom: unchecked")
    # The dependency audit must work even when a file turns warnings back off.
    reject(root, "formal/lean/SearchLimit.lean", "def normalizeLimit",
           "set_option warningAsError false in\ntheorem unchecked : False := by sorry\n"
           "def normalizeLimit", "unapproved axiom: sorryAx in unchecked")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        check(Path(tmp))
