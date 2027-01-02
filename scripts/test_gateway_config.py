from pathlib import Path
import re
import unittest


class GatewayConfigTest(unittest.TestCase):
    def test_bundled_local_backend_is_enabled_with_supported_type(self):
        config = Path(__file__).with_name("gateway-config.yaml").read_text(encoding="utf-8")
        backends = re.search(r"(?m)^backends:[ \t]*\n((?:[ \t].*\n|\n)*)", config)
        self.assertIsNotNone(backends, "Missing bundled Gateway backends section")
        local = re.search(r"(?m)^    fusion-mlx:[ \t]*\n((?:        .*\n)*)", backends[1])
        self.assertIsNotNone(local, "Missing bundled Gateway fusion-mlx backend")
        for setting in ("type: fusion-mlx", "enabled: true"):
            with self.subTest(setting=setting):
                self.assertTrue(
                    re.search(rf"(?m)^        {setting}[ \t]*(?:#.*)?$", local[1]),
                    f"Bundled Gateway fusion-mlx backend must set {setting}",
                )


if __name__ == "__main__":
    unittest.main()
