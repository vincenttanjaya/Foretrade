import os
from pathlib import Path
import subprocess
import sys
import unittest

WRAPPER = Path(__file__).with_name("no_network.py")

# A client that takes its proxy from the environment, as Go's do.
CALL = """
import http.client
import os
from urllib.parse import urlsplit
p = urlsplit(os.environ["HTTPS_PROXY"])
c = http.client.HTTPSConnection(p.hostname, p.port, timeout=5)
c.set_tunnel("prices.example", 443)
try:
    c.request("GET", "/?token=s3cret")
except OSError as e:
    print("refused:", e)
"""


class NoNetworkTest(unittest.TestCase):
    def run_wrapped(self, code):
        env = dict(os.environ, NO_PROXY="*", HTTPS_PROXY="http://192.0.2.1:9")
        return subprocess.run([sys.executable, str(WRAPPER), sys.executable, "-c", code], capture_output=True, text=True, timeout=30, env=env,
                              cwd=WRAPPER.parent)

    def test_quiet_command_keeps_its_exit_code(self):
        for code in (0, 1, 3):
            result = self.run_wrapped("import sys; print('ran'); sys.exit(%d)" % code)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (code, "ran\n", ""))

    def test_call_is_refused_named_and_fails(self):
        result = self.run_wrapped(CALL)
        self.assertEqual(result.returncode, 1)
        self.assertIn("refused:", result.stdout)
        self.assertIn("FAIL: tests make no network calls, but ci asked for: prices.example:443", result.stderr)
        self.assertNotIn("s3cret", result.stderr)

    def test_bypass_is_taken_away(self):
        result = self.run_wrapped("import os; print([k for k in os.environ if k.lower() == 'no_proxy'], os.environ['HTTPS_PROXY'].startswith('http://127.0.0.1:'))")
        self.assertEqual(result.stdout, "[] True\n")


if __name__ == "__main__":
    unittest.main()
