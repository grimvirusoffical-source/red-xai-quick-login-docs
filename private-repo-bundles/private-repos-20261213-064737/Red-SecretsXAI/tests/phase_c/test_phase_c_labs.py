"""Smoke tests for Phase C labs (ROADMAP-v0.3)."""
from __future__ import annotations
import json, os, subprocess, sys, unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

class PhaseCLabs(unittest.TestCase):
    def test_failure_lab_all_rejected(self):
        r = subprocess.run([sys.executable, str(ROOT / "labs/failure/run_failure_lab.py")],
                           cwd=str(ROOT), capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        data = json.loads((ROOT / "labs/failure/results/failure_summary.json").read_text())
        self.assertTrue(data["all_rejected"])

    def test_perf_dashboard_writes(self):
        r = subprocess.run([sys.executable, str(ROOT / "labs/perf/run_perf_dashboard.py")],
                           cwd=str(ROOT), capture_output=True, text=True, timeout=120)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        data = json.loads((ROOT / "labs/perf/dashboard.json").read_text())
        self.assertIn("seal3_1024_ms", data["stages_ms"])

    def test_damage_lab_runs(self):
        r = subprocess.run([sys.executable, str(ROOT / "labs/damage/run_damage_lab.py"), "--seed", "42"],
                           cwd=str(ROOT), capture_output=True, text=True, timeout=180)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        summary = ROOT / "labs/damage/regressions/summary_seed42.json"
        self.assertTrue(summary.is_file())

    def test_public_sample_exists_no_secret_marker(self):
        sample = ROOT / "samples/public/diagnostic.png"
        self.assertTrue(sample.is_file(), "run labs/damage or samples builder first")
        meta = ROOT / "samples/public/README.md"
        self.assertTrue(meta.is_file())
        text = meta.read_text().lower()
        self.assertIn("no real secrets", text)

if __name__ == "__main__":
    unittest.main()
