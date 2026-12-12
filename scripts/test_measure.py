"""Faults in an input arm must prevent scripts/measure.sh from publishing a ratio."""
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("measure.sh").read_text()
FUNCTIONS = SCRIPT[SCRIPT.index("rule() {"):SCRIPT.index("# ⚠ PORCELAIN")]
FIXTURE = r"""
set -euo pipefail
SCRATCH=$PWD
MRW=serve
GOFILES=(a.go b.go)
git() { printf '%s\n' a.go b.go; }
serve() {
    echo call >> calls
    if [ "$CASE" = both-miss ]; then echo "mrw: no match: none" >&2; return 1; fi
    printf '==> a.go  2L  10B  sha 1234\n@@ 1-2\n 1| package a\n 2| \n'
    if [ "$1" = read ] && [ "$2" = --grep ]; then
        printf '==> b.go  2L  10B  sha 1234\n@@ 1-2\n 1| package b\n 2| \n'
    fi
}
command() {
    if [ "$1" = -v ]; then
        [ "$2" = rg ] && [ "$ARM" = rg ]
    else
        builtin command "$@"
    fi
}
search() {
    case "$CASE" in
        none|both-miss) return 1 ;;
        error) echo 'a.go:1:package a'; return 2 ;;
        missing) echo 'a.go:1:package a' ;;
        wrong) printf '%s\n' 'a.go:1:package a' 'b.go:2:package b' ;;
        ok) printf '%s\n' 'b.go:1:package b' 'a.go:1:package a' ;;
    esac
}
rg() { search; }
grep() {
    if [ "$ARM" = grep ] && [ "$1" = -nH ]; then search; else builtin command grep "$@"; fi
}
"""


class Measure(unittest.TestCase):
    def arm(self, arm, case, cmd):
        with tempfile.TemporaryDirectory() as d:
            for name in ("a", "b"):
                Path(d, name + ".go").write_text(f"package {name}\n\n")
            p = subprocess.run(["bash", "-c", FIXTURE + FUNCTIONS + "\n" + cmd], cwd=d,
                               env={**os.environ, "ARM": arm, "CASE": case}, capture_output=True, text=True, timeout=5)
            calls = Path(d, "calls")
            return p, calls.read_text().count("call") if calls.exists() else 0

    def test_one_snapshot_supplies_spans_and_bytes(self):
        p, calls = self.arm("rg", "ok", "measure example a.go")
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(calls, 1)
        self.assertRegex(p.stdout, r"WHOLE\s+11\s+54\s")

    def test_search_arms_must_agree_on_sites(self):
        for arm in ("rg", "grep"):
            p, calls = self.arm(arm, "both-miss", "measure_find '^package '")
            self.assertEqual((p.returncode, calls), (0, 1), p.stderr)
            self.assertNotIn("bytes, vs", p.stdout)
            self.assertIn("skipped", p.stderr)
            for case in ("error", "missing", "wrong", "none", "ok"):
                with self.subTest(arm=arm, case=case):
                    p, _ = self.arm(arm, case, "measure_find '^package '")
                    self.assertEqual(p.returncode == 0, case == "ok", p.stderr)
                    self.assertEqual("bytes, vs" in p.stdout, case == "ok", p.stdout)
