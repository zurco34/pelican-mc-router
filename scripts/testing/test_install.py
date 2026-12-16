import base64
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "install.py"
ANSWERS = "\n".join((
    "pelican-mc-router:candidate-local", "https://identity.example.test",
    "router-fixture", "", "", "", "192.0.2.4/32", "panel.example.test", "",
))


class InstallTests(unittest.TestCase):
    def run_install(self, destination, answers=ANSWERS):
        return subprocess.run([sys.executable, str(SCRIPT), str(destination), "--engine", "podman"],
                              input=answers, text=True, capture_output=True, timeout=10)

    def test_prepares_private_configuration_with_separate_credentials(self):
        with tempfile.TemporaryDirectory() as temporary:
            destination = Path(temporary) / "first deployment"
            result = self.run_install(destination)
            self.assertEqual(result.returncode, 0, result.stderr)
            token = destination / "secrets" / "bootstrap-token"
            keyring = destination / "credential-keys" / "keyring"
            for folder in (destination, token.parent, keyring.parent):
                self.assertEqual(stat.S_IMODE(folder.stat().st_mode), 0o700)
            for path in (token, keyring, destination / ".env"):
                self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            self.assertGreaterEqual(len(token.read_text().strip()), 48)
            self.assertEqual(len(base64.b64decode(keyring.read_text().strip(), validate=True)), 32)
            model = (destination / ".env").read_text()
            for credential in (token.read_text().strip(), keyring.read_text().strip()):
                self.assertNotIn(credential, result.stdout + result.stderr + model)
            for setting in ("DASHBOARD_AUTH_ENABLED=true", "BIND_ADDRESS=127.0.0.1",
                            "MANAGEMENT_PANEL_CIDRS=192.0.2.4/32", "MANAGEMENT_PANEL_DNS_SUFFIXES=panel.example.test"):
                self.assertIn("PELICAN_MC_ROUTER_" + setting, model)
            self.assertIn("podman unshare chown", result.stdout)
            self.assertTrue((destination / "docker-compose.yml").is_file())
            self.assertTrue((destination / "docker-compose.credentials.yml").is_file())
            self.assertEqual((destination / ".gitignore").read_text().splitlines(),
                             ["/.env", "/secrets/", "/credential-keys/"])
            original = token.read_bytes()
            self.assertNotEqual(self.run_install(destination).returncode, 0)
            self.assertEqual(token.read_bytes(), original)

    def test_rejects_unsafe_inputs_and_leaves_no_partial_deployment(self):
        with tempfile.TemporaryDirectory() as temporary:
            for answers in (
                "router:latest\n",
                ANSWERS.replace("https://identity.example.test", "http://identity.example.test"),
                ANSWERS.replace("192.0.2.4/32", "0.0.0.0/0"),
                ANSWERS.replace("router-fixture", "${UNTRUSTED}"),
            ):
                with self.subTest(answers=answers):
                    destination = Path(temporary) / "new-install"
                    self.assertNotEqual(self.run_install(destination, answers).returncode, 0)
                    self.assertFalse(destination.exists())
