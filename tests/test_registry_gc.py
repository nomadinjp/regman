"""Exercise maintenance ordering and recovery without accessing Docker.

Run with: python3 -m unittest discover -s tests -v
Requires Jinja2 and PyYAML, both provided by an Ansible installation.
"""

import fcntl
import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest

from jinja2 import Environment, StrictUndefined
import yaml


ROOT = Path(__file__).resolve().parents[1]
FAKE_DOCKER = r"""#!/usr/bin/env python3
import json
import os
from pathlib import Path
import signal
import sys

path = Path(os.environ["GC_TEST_STATE"])
state = json.loads(path.read_text())
args = sys.argv[1:]
state["calls"].append(args)
result = 0
output = ""
scenario = state["scenario"]
if args[0] == "compose":
    action = args[3]
    if action == "ps":
        output = "abcdef123456789"
    elif action == "stop":
        state["running"] = scenario == "stop_ineffective"
        if scenario == "stop_failed":
            result = 7
    elif action == "run":
        if state["running"]:
            result = 99
        else:
            state["gc_started"] = True
            state["collector"] = scenario in ("orphan", "unverifiable", "interrupted")
            if scenario in ("gc_failed", "orphan", "unverifiable"):
                result = 42
            elif scenario == "interrupted":
                result = 143
    elif action == "start":
        if state["collector"]:
            result = 99
        elif scenario == "restart_failed":
            result = 8
        else:
            state["running"] = True
elif args[0] == "inspect":
    output = str(state["running"]).lower()
elif args[:2] == ["container", "ls"]:
    if scenario == "unverifiable" and state["gc_started"]:
        result = 1
    elif state["collector"]:
        output = "gc-container"
else:
    result = 98
path.write_text(json.dumps(state))
if args[:1] == ["compose"] and args[3] == "run" and scenario == "interrupted":
    os.kill(os.getppid(), signal.SIGTERM)
if output:
    print(output)
sys.exit(result)
"""


class RegistryGCTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="regman-gc-test-")
        self.addCleanup(self.temporary.cleanup)
        self.project = Path(self.temporary.name) / "project with spaces"
        self.project.mkdir()
        self.state_path = self.project / "state.json"
        binary_dir = self.project / "bin"
        binary_dir.mkdir()
        docker = binary_dir / "docker"
        docker.write_text(FAKE_DOCKER)
        docker.chmod(0o755)
        self.environment = {
            **os.environ,
            "PATH": f"{binary_dir}:{os.environ.get('PATH', '/usr/bin:/bin')}",
            "GC_TEST_STATE": str(self.state_path),
        }
        play = yaml.safe_load(
            (ROOT / "ansible/setup-registry-gc.yml").read_text()
        )[0]
        self.settings = {
            **play["vars"],
            "registry_project_path": str(self.project),
        }
        self.jinja = Environment(undefined=StrictUndefined)
        self.jinja.filters["quote"] = shlex.quote
        self.jinja.filters["bool"] = bool
        self.template = self.jinja.from_string(
            (ROOT / "ansible/templates/registry-gc.sh.j2").read_text()
        )
        self.script = self.project / "registry-gc.sh"

    def run_gc(self, scenario="success", arguments=(), initially_running=True):
        self.script.write_text(self.template.render(**self.settings))
        self.state_path.write_text(
            json.dumps({
                "scenario": scenario,
                "running": initially_running,
                "collector": False,
                "gc_started": False,
                "calls": [],
            })
        )
        process = subprocess.run(
            ["bash", str(self.script), *arguments],
            env=self.environment, text=True, capture_output=True, timeout=10,
        )
        return process, json.loads(self.state_path.read_text())

    @staticmethod
    def compose_actions(state):
        return [call[3] for call in state["calls"] if call[0] == "compose"]

    def test_success_stops_before_gc_and_restores_service(self):
        process, state = self.run_gc()
        self.assertEqual(process.returncode, 0, process.stderr)
        actions = self.compose_actions(state)
        self.assertLess(actions.index("stop"), actions.index("run"))
        self.assertLess(actions.index("run"), actions.index("start"))
        self.assertTrue(state["running"])
        run = next(call for call in state["calls"] if call[:1] == ["compose"] and call[3] == "run")
        self.assertIn("--delete-untagged", run)
        self.assertIn("/etc/distribution/config.yml", run)

    def test_gc_failure_restores_service_and_preserves_failure(self):
        process, state = self.run_gc("gc_failed")
        self.assertEqual(process.returncode, 42, process.stderr)
        self.assertTrue(state["running"])

    def test_failed_stop_aborts_without_running_gc(self):
        process, state = self.run_gc("stop_failed")
        self.assertEqual(process.returncode, 7, process.stderr)
        self.assertFalse(state["gc_started"])
        self.assertNotIn("start", self.compose_actions(state))

    def test_ineffective_stop_does_not_run_gc(self):
        process, state = self.run_gc("stop_ineffective")
        self.assertNotEqual(process.returncode, 0)
        self.assertFalse(state["gc_started"])

    def test_restart_failure_is_reported(self):
        process, state = self.run_gc("restart_failed")
        self.assertNotEqual(process.returncode, 0)
        self.assertFalse(state["running"])

    def test_originally_stopped_service_stays_stopped(self):
        process, state = self.run_gc(initially_running=False)
        self.assertNotEqual(process.returncode, 0)
        self.assertNotIn("start", self.compose_actions(state))
        self.assertFalse(state["gc_started"])

    def test_dry_run_and_untagged_flags_reach_collector(self):
        process, state = self.run_gc(arguments=("--dry-run", "--delete-untagged"))
        self.assertEqual(process.returncode, 0, process.stderr)
        run = next(call for call in state["calls"] if call[:1] == ["compose"] and call[3] == "run")
        self.assertIn("--dry-run", run)
        self.assertIn("--delete-untagged", run)

    def test_untagged_cleanup_can_be_disabled_in_configuration(self):
        self.settings["registry_gc_delete_untagged"] = False
        process, state = self.run_gc()
        self.assertEqual(process.returncode, 0, process.stderr)
        run = next(call for call in state["calls"] if call[:1] == ["compose"] and call[3] == "run")
        self.assertNotIn("--delete-untagged", run)

    def test_remaining_or_unverifiable_collector_blocks_restore(self):
        for scenario in ("orphan", "unverifiable"):
            with self.subTest(scenario=scenario):
                process, state = self.run_gc(scenario)
                self.assertNotEqual(process.returncode, 0)
                self.assertNotIn("start", self.compose_actions(state))
                self.assertFalse(state["running"])

    def test_termination_leaves_registry_stopped_for_manual_recovery(self):
        process, state = self.run_gc("interrupted")
        self.assertNotEqual(process.returncode, 0)
        self.assertFalse(state["running"])
        self.assertNotIn("start", self.compose_actions(state))

    def test_lock_contention_skips_without_touching_docker(self):
        with (self.project / ".registry-gc.lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            process, state = self.run_gc()
        self.assertEqual(process.returncode, 0, process.stderr)
        self.assertEqual(state["calls"], [])

    def test_unknown_argument_does_not_touch_docker(self):
        process, state = self.run_gc(arguments=("--unexpected",))
        self.assertEqual(process.returncode, 2)
        self.assertEqual(state["calls"], [])


if __name__ == "__main__":
    unittest.main()
