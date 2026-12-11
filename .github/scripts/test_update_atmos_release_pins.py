import importlib.util
import base64
from pathlib import Path
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("update-atmos-release-pins.py")
spec = importlib.util.spec_from_file_location("release_pins", SCRIPT)
pins = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pins)


class UpdatePinsTest(unittest.TestCase):
    def test_multifile_idempotence_and_exclusions(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in pins.PATTERNS:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text((pins.ROOT / name).read_text())
            excluded = root / "tests" / "fixtures" / "example.yaml"
            excluded.parent.mkdir(parents=True)
            excluded.write_text('atmos-version: "1.1.1"\n')
            self.assertEqual(len(pins.PATTERNS), pins.update_pins(root, "v9.8.7"))
            for name in pins.PATTERNS:
                self.assertIn("9.8.7", (root / name).read_text())
            self.assertEqual('atmos-version: "1.1.1"\n', excluded.read_text())
            before = {name: (root / name).read_bytes() for name in pins.PATTERNS}
            self.assertEqual(0, pins.update_pins(root, "v9.8.7"))
            self.assertEqual(before, {name: (root / name).read_bytes() for name in pins.PATTERNS})

    def test_invalid_manifest_fails_before_any_write(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in pins.PATTERNS:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text((pins.ROOT / name).read_text())
            bad = root / list(pins.PATTERNS)[-1]
            bad.write_text("no managed pin\n")
            first = root / next(iter(pins.PATTERNS))
            before = first.read_bytes()
            with self.assertRaises(ValueError):
                pins.update_pins(root, "9.8.7")
            self.assertEqual(before, first.read_bytes())

    def test_stable_versions_and_release_order(self):
        self.assertEqual("v1.11.0", pins.select_version("v1.10.9", "v1.11.0"))
        self.assertEqual("v1.11.0", pins.select_version("v1.11.0", "v1.9.99"))
        self.assertEqual("v1.11.0", pins.select_version("v1.11.0", "v1.11.0"))
        for bad in ("v1.2.3-rc.1", "latest", "1.2", "v01.2.3"):
            with self.assertRaises(ValueError):
                pins.bare_version(bad)

    def test_release_assets_and_stable_metadata(self):
        metadata = {"tag_name": "v1.2.3", "draft": False, "prerelease": False, "id": 42}
        assets = [{"name": name, "state": "uploaded"} for name in pins.required_assets("1.2.3")]

        def api(path):
            return assets if "/assets?" in path else metadata

        pins.verify_release("v1.2.3", api)
        assets.pop()
        with self.assertRaisesRegex(ValueError, "missing uploaded assets"):
            pins.verify_release("v1.2.3", api)
        metadata["prerelease"] = True
        with self.assertRaisesRegex(ValueError, "published stable"):
            pins.verify_release("v1.2.3", api)

    def test_existing_branch_version_is_preserved_for_ordering(self):
        lock = b"version: 1\ntracks:\n  default:\n    atmos:\n      version: v1.235.0\n"
        def api(path):
            if "/contents/" in path:
                return {"encoding": "base64", "content": base64.b64encode(lock).decode()}
            return {"name": "chore/update-plugin-version"}
        pending = pins.previous_pr_version(api)
        self.assertEqual("v1.235.0", pending)
        self.assertEqual(pending, pins.select_version("v1.234.0", pending))

    def test_unreadable_branch_lock_fails_closed(self):
        def api(path):
            if "/contents/" in path:
                return {"encoding": "base64", "content": base64.b64encode(b"unexpected").decode()}
            return {}
        with self.assertRaisesRegex(ValueError, "Cannot read Atmos version"):
            pins.previous_pr_version(api)


if __name__ == "__main__":
    unittest.main()
