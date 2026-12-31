"""Paketplan und Sperren ohne Schreibzugriff auf APT testen."""
from pathlib import Path
import runpy
import sys
from types import SimpleNamespace as Record
import unittest
from unittest.mock import patch

import apt_pkg


worker = runpy.run_path(sys.argv.pop(1) if len(sys.argv) > 1 else
                        str(Path(__file__).resolve().parents[2] / "packaging/update/oraos-packages"))
apt_pkg.init()
Refused = worker["Refused"]


def package(name="apt", source="apt"):
    origin = Record(trusted=True, archive="stable", origin="Debian", codename="trixie-security")
    version = Record(version="2.0-1", sha256="a" * 64, source_name=source,
                     source_version="2.0-1", origins=[origin])
    return Record(shortname=name, name=name, fullname=name + ":amd64",
                  installed=Record(version="1.0"), is_installed=True,
                  candidate=version, versions=[version], _pkg=Record(selected_state=1),
                  is_upgradable=True, marked_keep=False, marked_upgrade=True,
                  marked_delete=False, marked_reinstall=False, marked_downgrade=False)


class Cache(dict):
    broken_count = delete_count = 0

    def upgrade(self, dist_upgrade):
        assert dist_upgrade

    def __iter__(self):
        return iter(self.values())

    def get_changes(self):
        return [p for p in self if not p.marked_keep]


class PackageTests(unittest.TestCase):
    def setUp(self):
        self.apt = package()
        self.cache = Cache(apt=self.apt)

    def plan(self):
        return worker["preview"](self.cache, "trixie")[0]

    def test_hash_and_confirmation(self):
        old = self.plan()
        self.apt.candidate.sha256 = "b" * 64
        new = self.plan()
        self.assertNotEqual(old["plan"], new["plan"])
        with self.assertRaisesRegex(Refused, "changed"):
            worker["apply"](self.cache, new, set(), old)

    def test_held(self):
        self.apt.marked_keep = True
        self.assertEqual(self.plan()["held"], 1)
        self.assertNotIn("plan", self.plan())
        self.apt.marked_keep = False
        self.apt._pkg.selected_state = apt_pkg.SELSTATE_HOLD
        with self.assertRaisesRegex(Refused, "blocked"):
            self.plan()

    def test_unsafe_plans(self):
        origin = self.apt.candidate.origins[0]
        for obj, attr, value in [(origin, "codename", "forky"), (origin, "trusted", False),
                                 (origin, "origin", "Other"), (self.cache, "delete_count", 1),
                                 (self.cache, "broken_count", 1), (self.apt, "shortname", "oraos"),
                                 (self.apt, "marked_downgrade", True), (self.apt.candidate, "sha256", ""),
                                 (self.apt.candidate, "version", "0.5")]:
            with self.subTest(attr=attr), patch.object(obj, attr, value):
                with self.assertRaisesRegex(Refused, "blocked"):
                    self.plan()

    @patch("subprocess.run", return_value=Record(returncode=0, stdout="1.0"))
    def test_zfs_and_new_kernel_require_matching_headers(self, modinfo):
        k = "6.12.9000+deb13-amd64"
        for name in ("zfs-dkms", "zfsutils-linux"):
            self.cache[name] = package(name, "zfs-linux")
        self.cache["image"] = package("linux-image-" + k, "linux")
        with patch("pathlib.Path.is_dir", return_value=False), patch("pathlib.Path.glob", return_value=[]), \
                patch("platform.release", return_value=k):
            with self.assertRaisesRegex(Refused, "blocked"):
                self.plan()
            self.cache["linux-headers-" + k] = package("linux-headers-" + k, "linux")
            self.assertEqual(sum(p["zfs"] for p in self.plan()["packages"]), 2)
            self.cache["zfs-dkms"].candidate.source_version = "1.9"
            with self.assertRaisesRegex(Refused, "blocked"):
                self.plan()

    def test_failed_module_not_hidden_by_new_update(self):
        self.cache["zfs-dkms"] = package("zfs-dkms", "zfs-linux")
        # Die Kandidatenversion lässt das bereits installierte Modul nicht bestehen.
        with patch("subprocess.run", return_value=Record(returncode=0, stdout="2.0-1")):
            with self.assertRaisesRegex(Refused, "module"):
                self.plan()

    def test_wrong_module_or_incomplete_install(self):
        with patch("subprocess.run", return_value=Record(returncode=0, stdout="2.2.0-1")):
            with self.assertRaisesRegex(Refused, "module"):
                worker["verify_modules"]({"test"}, "2.3.0-1")
            with patch("builtins.print"), self.assertRaisesRegex(Refused, "install"):
                worker["check_dpkg"]("install")


if __name__ == "__main__":
    unittest.main()
