import importlib.util
from pathlib import Path
import plistlib
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("installer", Path(__file__).with_name("install-macos-updater.py"))
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)


class RunAtLoadTest(unittest.TestCase):
    def test_existing_plist_is_switched_to_run_at_load(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "console.plist"
            job = dict(Label="com.example.fusion-console", ProgramArguments=["/x/fusion-console", "-open"],
                       RunAtLoad=False, KeepAlive=False, EnvironmentVariables={"FUSION_CONSOLE_DIR": "/x"})
            path.write_bytes(plistlib.dumps(job, fmt=plistlib.FMT_BINARY))
            installer.ensure_run_at_load(path, plistlib.loads(path.read_bytes()))
            self.assertEqual(plistlib.loads(path.read_bytes()), dict(job, RunAtLoad=True))

    def test_already_enabled_plist_is_left_untouched(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "console.plist"
            raw = plistlib.dumps(dict(Label="l", ProgramArguments=["/x/fusion-console"], RunAtLoad=True),
                                 fmt=plistlib.FMT_BINARY)
            path.write_bytes(raw)
            installer.ensure_run_at_load(path, plistlib.loads(raw))
            self.assertEqual(path.read_bytes(), raw)


if __name__ == "__main__":
    unittest.main()
