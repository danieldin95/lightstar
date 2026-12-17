"""Offline checks for the portable skill, including an isolated Python import."""

import contextlib
import io
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
from zipfile import ZipFile

from package_polarstar_env import SKILL, package


class PolarStarEnvTests(unittest.TestCase):
    def test_isolated_archive(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            output = root / "skill.zip"
            package(output)
            with ZipFile(output) as archive:
                archive.extractall(root)
            skill = root / "polarstar-env"
            for item in ("SKILL.md", "assets/env.example.json", "references/polarstar.md",
                         "agents/openai.yaml", "LICENSE"):
                self.assertTrue((skill / item).is_file(), item)
            subprocess.run([sys.executable, "-I", "-S", "-B", "polarstar-env/scripts/run_env.py",
                            "--help"], cwd=root, stdout=subprocess.PIPE, check=True)

    def setUp(self):
        with patch.object(sys, "path", sys.path.copy()):
            self.runner = runpy.run_path(str(SKILL / "scripts" / "run_env.py"))

    def test_result_needs_both_post_create_and_unique_case_summary(self):
        passed = "automation_RESULT rc=0"
        for stage, state, log, expected in (
            ("post-create", "done", passed, ("passed", 0)),
            ("post-create", "done", "automation_RESULT rc=7", ("case_failed", 7)),
            ("post-create", "failed", passed, ("bootstrap_failed", None)),
            ("clone", "done", passed, ("unconfirmed", None)),
            ("post-create", "done", "no cases", ("unconfirmed", None)),
            ("post-create", "done", passed + "\n" + passed, ("unconfirmed", None)),
        ):
            with self.subTest(stage=stage, state=state, log=log):
                payload = {"bootstrap": {"stage": stage, "state": state}, "log": log}
                self.assertEqual(self.runner["verdict"](payload, "automation"), expected)

    def test_failed_cluster_task_stops_before_reading_logs(self):
        polar = Mock()
        polar.request.return_value = {"state": "failed", "target": "demo"}
        with contextlib.redirect_stdout(io.StringIO()):
            result = self.runner["follow"](polar, "demo", "ct-1", Mock(timeout=30))
        self.assertEqual(result, 1)
        polar.request.assert_called_once_with("GET", "/api/v1/cluster/tasks/ct-1")
        polar.cluster_environment_log_follow.assert_not_called()

    def test_example_cannot_submit_as_is(self):
        with self.assertRaises(ValueError):
            self.runner["read_spec"](SKILL / "assets" / "env.example.json")


if __name__ == "__main__":
    unittest.main()
