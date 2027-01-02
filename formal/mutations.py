"""Run the formal guards against one deliberate defect at a time, outside the checkout."""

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

    isolation = "formal/lean/ProjectIsolation.lean"
    reject(root, isolation, "if access = .bound p ∧", "if access ≠ .missing ∧",
           "fixture 10 localEdit).isNone = true")
    reject(root, isolation, "(db c.key).all (fun row => row.owner == p) && ",
           "", "mixedOwners).isNone = true")
    reject(root, isolation, " && endpointsLocal next p c)",
           ")", "foreignPair).isNone = true")
    reject(root, "internal/store/save.go", "if !local {", "if false && !local {",
           "Lean isolation", "TestProject_LeanIsolation")

    identity = "formal/lean/MemoryIdentity.lean"
    reject(root, identity, "decide (a = b)",
           "decide ({ a with learned := a.learned.mergeSort } = "
           "{ b with learned := b.learned.mergeSort })",
           "!duplicate tabs spaces")
    reject(root, identity, "decide (a = b)",
           "decide ({ a with title := [], learned := a.title ++ a.learned } = "
           "{ b with title := [], learned := b.title ++ b.learned })",
           "!duplicate tabs shifted")

    reject(root, "internal/db/identity.go", "words = append(words, string(b))",
           "words = append(words, strings.ToLower(strings.Trim(string(b), `\"`)))",
           "Lean = false")

    reject(root, "formal/lean/Candidates.lean", ".take 3", ".take 2", "ids [c 4 1 2")
    reject(root, "internal/store/judge.go", "relatedFloorNum = 8", "relatedFloorNum = 12",
           ", Lean = ")
    reject(root, "formal/lean/Judgment.lean", "if confirmed then .retire else .reject",
           "if confirmed || true then .retire else .reject", "Judgment.lean")
    reject(root, "internal/store/judge.go", 'return "retired", confirmed', 'return "retired", true',
           "Go = retired, Lean = rejected")

    reject(root, "internal/store/judge.go", "return !unicode.IsLetter(r) && ",
           "return !(r < 128 && unicode.IsLetter(r)) && ", "related pairs")

    graph = "internal/graph/query.go"
    # The original defect: test rows use up the cap and hide production callers.
    reject(root, graph, 'apart := !strings.HasSuffix(file, "_test.go")', "apart := false",
           "callers of", "TestGraph_LeanCallers")
    reject(root, graph, "ORDER BY (s.package != ?), s.qname", "ORDER BY (s.package = ?), s.qname",
           "callers of", "TestGraph_LeanCallers")
    reject(root, graph, "if len(*out) >= maxNeighbors {", "if len(*out) > maxNeighbors {",
           "callers of", "TestGraph_LeanCallers")
    reject(root, graph, "FROM up WHERE sym <> ? LIMIT ?)`, id, id,", "FROM up LIMIT ?)`, id,",
           "callers of", "TestGraph_LeanCallers")
    walk = "formal/lean/CallerWalk.lean"
    reject(root, walk, "!(apart && g.test s)", "true || !(apart && g.test s)", "CallerWalk.lean")
    reject(root, walk, "decide (cap < (callerRows", "decide (cap + 1 < (callerRows", "CallerWalk.lean")

    reject(root, "formal/lean/SkillRules.lean", 'v == "applicable"', 'v == "unsure"', "SkillRules.lean")
    reject(root, "internal/store/skill_rules.go", "r.verdict='applicable'", "r.verdict='unsure'",
           "rule_conflict", "TestSkillRules_Lean")
    recaps = "formal/lean/Retention.lean"
    reject(root, recaps, "r.pinned ||", "false ||", "Retention.lean")
    reject(root, recaps, "length < limit\n\ntheorem", "length + 1 < limit\n\ntheorem", "Retention.lean")
    save = "internal/store/save.go"
    reject(root, save, "AND scope = 'personal' AND pinned = 0", "AND scope = 'personal'",
           "recaps kept: Go = ", "TestRetention_LeanRecaps")
    reject(root, save, "ORDER BY older, created_at DESC", "ORDER BY created_at DESC",
           "recaps kept: Go = ", "TestRetention_LeanRecaps")
    rules = "formal/lean/ContextRules.lean"
    reject(root, rules, "total - main - titles⟩", "0⟩", "ContextRules.lean")
    budget = "internal/store/context_budget.go"
    # The original defect: refresh hid every rule past the fifth.
    reject(root, budget, 'expected["user_rule"] = rulesTotal',
           'expected["user_rule"] = min(rulesTotal, ruleLimit)',
           "rules: Go = ", "TestContext_LeanRules")
    reject(root, budget, "budgetConstrained := len(selected) < len(candidates)",
           "budgetConstrained := resp.OmittedCount > 0",
           "the budget was not reached", "TestContext_LeanRules")
    reject(root, "formal/lean/LearnedPreview.lean", "learned.length ≤ cap then",
           "learned.length ≤ cap + 1 then", "LearnedPreview.lean")
    preview = "internal/store/search_compact.go"
    reject(root, preview, "len(runes) <= LearnedPreviewMaxRunes", "len(runes) < LearnedPreviewMaxRunes",
           "Go preview differs", "TestSearch_LeanPreview")
    reject(root, preview, "len(runes) <= LearnedPreviewMaxRunes", "len(runes) <= LearnedPreviewMaxRunes+1",
           "Go preview differs", "TestSearch_LeanPreview")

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
    reject(root, "internal/store/lean_conformance_test.go", "func TestSearch_LeanReranking",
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
