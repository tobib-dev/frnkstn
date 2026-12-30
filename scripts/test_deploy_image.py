import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("deploy-image.sh")
MOCK = '''#!/usr/bin/env python3
import json, os, pathlib, sys
command = [pathlib.Path(sys.argv[0]).name, *sys.argv[1:]]
with open(os.environ["COMMAND_LOG"], "a") as log:
    log.write(json.dumps(command) + "\\n")
if command[:2] == ["railway", "api"]:
    print(json.dumps({"data": {"serviceInstance": {
        "service": {"projectId": os.environ.get("SOURCE_PROJECT", "project-id")},
        "source": {"image": os.environ.get("SOURCE_IMAGE", "example/frnkstn-api:latest"), "repo": None}
    }}}))
elif command[1] == os.environ.get("FAIL_STEP"):
    sys.exit(1)
'''


class DeployImageTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.log = self.root / "commands.jsonl"
        for command in ("docker", "railway"):
            mock = self.root / command
            mock.write_text(MOCK)
            mock.chmod(0o700)
        secret = self.root / "build credentials"
        secret.write_text("test-only credential")
        self.env = {
            **os.environ,
            "PATH": str(self.root) + os.pathsep + os.environ["PATH"],
            "NETRC_FILE": str(secret),
            "COMMAND_LOG": str(self.log),
            "SOURCE_PROJECT": "project-id",
            "SOURCE_IMAGE": "example/frnkstn-api:latest",
            "FAIL_STEP": "",
        }

    def run_script(self, *extra):
        return subprocess.run(
            ["bash", str(SCRIPT), "example/frnkstn-api", "project-id", "environment-id", "service-id", *extra],
            env=self.env, cwd=self.root, capture_output=True, text=True,
        )

    def commands(self):
        return [json.loads(line) for line in self.log.read_text().splitlines()]

    def test_build_push_then_pull_latest(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        commands = self.commands()
        self.assertEqual([cmd[:2] for cmd in commands], [
            ["railway", "api"], ["docker", "build"], ["docker", "push"], ["railway", "redeploy"],
        ])
        build = commands[1]
        self.assertEqual(build[build.index("--target") + 1], "api")
        self.assertIn("id=netrc,src=" + self.env["NETRC_FILE"], build)
        self.assertEqual(commands[2], ["docker", "push", "example/frnkstn-api:latest"])
        self.assertEqual(commands[3], [
            "railway", "redeploy", "--project", "project-id", "--environment", "environment-id",
            "--service", "service-id", "--from-source", "--yes", "--json",
        ])

    def test_rejects_wrong_source_before_building(self):
        for key, value in (("SOURCE_IMAGE", "different/image:latest"), ("SOURCE_PROJECT", "other-project")):
            with self.subTest(key=key):
                self.env["SOURCE_IMAGE"] = "example/frnkstn-api:latest"
                self.env["SOURCE_PROJECT"] = "project-id"
                self.env[key] = value
                self.assertNotEqual(self.run_script().returncode, 0)
        self.assertTrue(all(cmd[:2] == ["railway", "api"] for cmd in self.commands()))

    def test_does_not_deploy_after_build_or_push_failure(self):
        for step in ("build", "push"):
            with self.subTest(step=step):
                if self.log.exists():
                    self.log.unlink()
                self.env["FAIL_STEP"] = step
                self.assertNotEqual(self.run_script().returncode, 0)
                commands = self.commands()
                self.assertFalse(any(cmd[:2] == ["railway", "redeploy"] for cmd in commands))
                if step == "build":
                    self.assertFalse(any(cmd[:2] == ["docker", "push"] for cmd in commands))

    def test_tui_target(self):
        result = self.run_script("tui")
        self.assertEqual(result.returncode, 0, result.stderr)
        build = self.commands()[1]
        self.assertEqual(build[build.index("--target") + 1], "tui")

    def test_missing_secret_stops_before_remote_commands(self):
        self.env["NETRC_FILE"] = str(self.root / "missing")
        self.assertNotEqual(self.run_script().returncode, 0)
        self.assertFalse(self.log.exists())


if __name__ == "__main__":
    unittest.main()
