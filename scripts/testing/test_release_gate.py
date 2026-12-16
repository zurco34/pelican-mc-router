import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location("release_gate", Path(__file__).parents[1] / "release_gate.py")
g = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(g)
SHA = "a" * 40
REQUEST = {"version": "2.0.0", "source_fingerprint": "f" * 64}


class GateTests(unittest.TestCase):
    def fixture(self, *, result="success", main=SHA, tag=None, release=None):
        def read(path, missing=False):
            if path == "git/ref/heads/main":
                return {"object": {"sha": main}}
            if path.startswith("actions/workflows/"):
                return {"workflow_runs": [{"id": 1, "head_sha": SHA, "head_branch": "main", "event": "push", "status": "completed", "conclusion": result}]}
            if path.startswith("git/ref/tags/"):
                return tag
            if path.startswith("releases/tags/"):
                return release
            if path.startswith("git/tags/"):
                return {"object": {"sha": SHA, "type": "commit"}}
            self.fail("unexpected release API path")
        return read

    def test_exact_approved_main_with_both_checks(self):
        self.assertTrue(g.gate(SHA, REQUEST, "f" * 64, self.fixture()))

    def test_unapproved_or_changed_sources(self):
        for request in ({}, {**REQUEST, "version": "2.0.0;echo injected"}, {**REQUEST, "version": "02.0.0"}, {**REQUEST, "unexpected": True}):
            self.assertFalse(g.gate(SHA, request, "f" * 64, self.fixture()))
        self.assertFalse(g.gate(SHA, REQUEST, "e" * 64, self.fixture()))
        self.assertFalse(g.gate(SHA, REQUEST, "f" * 64, self.fixture(main="b" * 40)))
        self.assertFalse(g.gate("bad", REQUEST, "f" * 64, self.fixture()))

    def test_failed_pending_or_cancelled_checks(self):
        for result in (None, "failure", "cancelled", "skipped", "timed_out"):
            self.assertFalse(g.gate(SHA, REQUEST, "f" * 64, self.fixture(result=result)))

    def test_wrong_branch_event_sha_and_latest_retry(self):
        good = {"id": 1, "head_sha": SHA, "head_branch": "main", "event": "push", "status": "completed", "conclusion": "success"}
        for changes in ({"head_sha": "b"*40}, {"head_branch": "attacker"}, {"event": "pull_request"}):
            self.assertFalse(g.successful([{**good, **changes}], SHA))
        self.assertFalse(g.successful([], SHA))
        self.assertFalse(g.successful([{**good, "status": "in_progress"}], SHA))
        self.assertFalse(g.successful([good, {**good, "id": 2, "conclusion": None}], SHA))
        self.assertFalse(g.successful([good, {**good, "run_attempt": 2, "conclusion": "failure"}], SHA))

    def test_immutable_tags_and_recovery_before_release_creation(self):
        for kind in ("commit", "tag"):
            tag = {"object": {"sha": SHA, "type": kind}}
            self.assertTrue(g.gate(SHA, REQUEST, "f"*64, self.fixture(tag=tag)))
            self.assertFalse(g.gate(SHA, REQUEST, "f"*64, self.fixture(tag=tag, release={"id": 1})))
        with self.assertRaises(RuntimeError):
            g.gate(SHA, REQUEST, "f"*64, self.fixture(tag={"object": {"sha": "b"*40, "type": "commit"}}))

    def test_network_failure_never_authorizes(self):
        def failed(*args, **kwargs):
            raise RuntimeError("synthetic API outage")
        with self.assertRaises(RuntimeError):
            g.gate(SHA, REQUEST, "f"*64, failed)

    def test_fingerprint_binds_content_modes_and_paths_excluding_only_intent(self):
        # Use a temporary Git repository, never rewriting the project tree.
        import os
        original = os.getcwd()
        with tempfile.TemporaryDirectory() as directory:
            try:
                os.chdir(directory)
                subprocess.run(["git", "init", "-q"], check=True)
                Path(".github").mkdir()
                Path(g.REQUEST).write_text("first intent")
                Path("source").write_text("first content")
                subprocess.run(["git", "add", "."], check=True)
                def tree():
                    return subprocess.check_output(["git", "write-tree"]).decode().strip()
                before = g.fingerprint(tree())
                Path(g.REQUEST).write_text("different intent")
                subprocess.run(["git", "add", "."], check=True)
                self.assertEqual(before, g.fingerprint(tree()))
                Path("source").write_text("changed content")
                subprocess.run(["git", "add", "."], check=True)
                self.assertNotEqual(before, g.fingerprint(tree()))
                Path("source").write_text("first content")
                Path("source").chmod(0o755)
                subprocess.run(["git", "add", "."], check=True)
                self.assertNotEqual(before, g.fingerprint(tree()))
            finally:
                os.chdir(original)


if __name__ == "__main__":
    unittest.main()
