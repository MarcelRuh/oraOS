"""Portable Docker projects without a running Docker daemon."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("exporter", Path(__file__).resolve().parents[2] / "scripts/export-compose.py")
exporter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(exporter)


class ExportTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.file = self.root / "docker-compose.yml"
        self.file.write_text("services: {}")
        self.target = self.root / "out"
        for name in ("config/.setting", "db/table"):
            p = self.root / name
            p.parent.mkdir()
            p.write_text(name)
        self.config = {
            "services": {"app": {"image": "example", "volumes": [
                {"type": "bind", "source": str(self.root / "config"), "target": "/config", "read_only": True},
                {"type": "volume", "source": "db", "target": "/database"}]}},
            "volumes": {"db": {"name": "project_db"}},
        }

    def docker(self, *args):
        if "config" in args:
            return json.dumps(self.config)
        if "inspect" in args:
            self.assertIn("project_db", args)
            return json.dumps([{"Mountpoint": str(self.root / "db"), "Driver": "local"}])
        self.assertIn("ps", args)
        return ""

    def test_backup(self):
        with patch.object(exporter, "docker", self.docker):
            exporter.export(self.file, self.target)
            with self.assertRaises((ValueError, FileExistsError)):
                exporter.export(self.file, self.target)
        doc = json.loads((self.target / "compose.yaml").read_text())
        bind = doc["services"]["app"]["volumes"][0]
        self.assertTrue(bind["read_only"])
        self.assertTrue(bind["source"].startswith("./"))
        self.assertEqual((self.target / "data" / bind["source"] / ".setting").read_text(), "config/.setting")
        self.assertEqual((self.target / "volumes/db/table").read_text(), "db/table")
        self.assertEqual(self.target.stat().st_mode & 0o777, 0o700)

    def test_incomplete(self):
        with patch.object(exporter, "docker", self.docker):
            (self.root / "config/.setting").unlink()
            (self.root / "config").rmdir()
            with self.assertRaises((ValueError, OSError)):
                exporter.export(self.file, self.target)
        self.assertFalse(self.target.exists())

    def test_running(self):
        with patch.object(exporter, "docker", return_value="running"):
            with self.assertRaises(ValueError):
                exporter.export(self.file, self.target)
        self.assertFalse(self.target.exists())


if __name__ == "__main__":
    unittest.main()
