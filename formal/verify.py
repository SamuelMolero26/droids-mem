"""Run from the repo root with Lean 4.37.1 on PATH."""

import json
import os
from pathlib import Path
import subprocess
import tempfile


# A prefix discovers new tests, but cannot tell us if a required test disappeared.
REQUIRED = {
    "internal/store": {
        "TestProject_LeanIsolation",
        "TestIdentity_LeanConformance",
        "TestRelated_LabelledLanguages",
        "TestCandidates_LeanConformance",
        "TestJudge_LeanConformance",
        "TestContext_LeanRules",
        "TestSkillRules_Lean",
        "TestRetention_LeanRecaps",
        "TestSearch_LeanPagination",
        "TestSearch_LeanPreview",
        "TestSearch_LeanReranking",
        "TestSearch_LeanMetrics",
        "TestSearch_LeanDefaultMetrics",
        "TestRecallBenchmark",
        "TestEval_SearchMetrics",
    },
    "internal/graph": {
        "TestGraph_LeanCallers",
    },
    "cmd/droids-mem": {
        "TestRecall_LeanGate",
        "TestRecall_LeanSelection",
        "TestHookRecallTaskEvidence",
    },
}


def audit():
    specs = sorted(Path("formal/lean").rglob("*.lean"))
    if not specs:
        raise SystemExit("No Lean specifications found")
    with tempfile.TemporaryDirectory() as tmp:
        env = dict(os.environ, LEAN_PATH=tmp)
        subprocess.run(["lean", "--root=formal", "-o", f"{tmp}/Audit.olean",
                        "formal/Audit.lean"], check=True)
        for spec in specs:
            # Each executable spec defines main, so load them independently.
            module = spec.stem
            subprocess.run(["lean", "-DwarningAsError=true", f"--root={spec.parent}",
                            "-o", f"{tmp}/{module}.olean", spec], check=True)
            subprocess.run(["lean", "--stdin"], env=env, check=True, text=True,
                           input=f"import Audit\nimport {module}\n#audit {module}\n")


def verify(package):
    selector = "^Test(Search_Lean|Recall_Lean)|^(" + "|".join(sorted(REQUIRED[package])) + ")$"
    result = subprocess.run(
        ["go", "test", "-json", "-count=1", "-tags", "lean_conformance",
         "-run", selector, f"./{package}"],
        text=True, stdout=subprocess.PIPE,
    )
    passed = set()
    skipped = set()
    for line in result.stdout.splitlines():
        event = json.loads(line)
        if result.returncode and "Output" in event:
            print(event["Output"], end="")
        if "Test" not in event:
            continue
        if event["Action"] == "pass":
            passed.add(event["Test"])
        elif event["Action"] == "skip":
            skipped.add(event["Test"])
    result.check_returncode()
    if skipped:
        raise SystemExit(f"{package}: skipped tests: {sorted(skipped)}")
    missing = REQUIRED[package] - passed
    if missing:
        raise SystemExit(f"{package}: missing passes: {sorted(missing)}")
    print(f"{package}: passed {sorted(name for name in passed if '/' not in name)}")


if __name__ == "__main__":
    audit()
    for package in REQUIRED:
        verify(package)
