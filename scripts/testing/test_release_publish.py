import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).parents[1]))
import release_publish as publish

DIGEST = "sha256:" + "a"*64
SHA = "b"*40


class PublicationTests(unittest.TestCase):
    def test_registry_errors_never_authorize_overwrite(self):
        for message in ("unauthorized: not found", "denied", "network timeout", "forbidden"):
            with patch.object(publish.subprocess, "run", return_value=subprocess.CompletedProcess([], 1, "", message)):
                with self.assertRaises(RuntimeError):
                    publish.inspect("ghcr.io/example/router:2.0.0")
        with patch.object(publish.subprocess, "run", return_value=subprocess.CompletedProcess([], 1, "", "manifest unknown: not found")):
            self.assertIsNone(publish.inspect("ghcr.io/example/router:2.0.0"))
        with patch.object(publish.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "Digest: "+DIGEST+"\n", "")):
            self.assertEqual(publish.inspect("image"), DIGEST)

    def test_existing_version_is_verified_and_reused(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {"GITHUB_OUTPUT": directory+"/outputs"}), \
                patch.object(publish, "identity", return_value=("2.0.0", SHA, "image")), \
                patch.object(publish, "inspect", return_value=DIGEST), patch.object(publish, "verify") as verify:
            publish.prepare()
            verify.assert_called_once_with("image", DIGEST, "2.0.0", SHA)
            self.assertIn("needs_build=false", Path(directory+"/outputs").read_text())

    def test_artifact_mismatch_stops_before_tag_or_release(self):
        with patch.dict(os.environ, {"RELEASE_DIGEST": DIGEST}), \
                patch.object(publish, "identity", return_value=("2.0.0", SHA, "image")), \
                patch.object(publish, "inspect", return_value="sha256:"+"c"*64), \
                patch.object(publish, "write_api") as write:
            with self.assertRaises(RuntimeError):
                publish.finish()
            write.assert_not_called()

    def test_failed_platform_runtime_stops_before_tag_or_release(self):
        with patch.dict(os.environ, {"RELEASE_DIGEST": DIGEST}), \
                patch.object(publish, "identity", return_value=("2.0.0", SHA, "image")), \
                patch.object(publish, "inspect", return_value=DIGEST), \
                patch.object(publish, "verify", side_effect=RuntimeError("runtime failed")), \
                patch.object(publish, "write_api") as write:
            with self.assertRaises(RuntimeError):
                publish.finish()
            write.assert_not_called()

    def test_both_platforms_are_required_before_runtime_checks(self):
        result = subprocess.CompletedProcess([], 0, '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}}]}', "")
        with patch.object(publish, "run", return_value=result), patch.object(publish.subprocess, "run") as boot:
            with self.assertRaises(RuntimeError):
                publish.verify("image", DIGEST, "2.0.0", SHA)
            boot.assert_not_called()

    def test_successful_publication_orders_verification_before_tag_and_attaches_identity(self):
        import json
        events = []
        def verify(*args):
            events.append("verified")
        def write(path, body):
            self.assertIn("verified", events)
            events.append(path)
            return {"sha": "c"*40}
        def api(path, missing=False):
            if path.startswith("git/ref/"):
                return None
            return {"tag_name": "v2.0.0", "published_at": "2026-12-16T00:00:00Z", "draft": False, "prerelease": False}
        def run(args, **kwargs):
            if args[:3] == ["gh", "release", "create"]:
                manifest = json.loads(Path(args[4]).read_text())
                self.assertEqual(manifest["revision"], SHA)
                self.assertEqual(manifest["digest"], DIGEST)
                self.assertEqual(manifest["aliases"], ["2.0", "2", "latest"])
                self.assertIn("git/refs", events)
                events.append("release")
            return subprocess.CompletedProcess(args, 0, "", "")
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {"RELEASE_DIGEST": DIGEST, "GITHUB_REPOSITORY": "example/router", "GITHUB_STEP_SUMMARY": directory+"/summary"}), \
                patch.object(publish, "identity", return_value=("2.0.0", SHA, "image")), \
                patch.object(publish, "inspect", return_value=DIGEST), patch.object(publish, "verify", side_effect=verify), \
                patch.object(publish, "write_api", side_effect=write), patch.object(publish, "run", side_effect=run), \
                patch.object(publish.gate, "api", side_effect=api), patch.object(publish.gate, "fingerprint", return_value="f"*64):
            publish.finish()
            self.assertEqual(events, ["verified", "git/tags", "git/refs", "release"])


if __name__ == "__main__":
    unittest.main()
