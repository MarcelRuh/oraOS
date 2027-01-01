"""Paketplan und Sperren ohne Schreibzugriff auf APT testen."""
import json
from pathlib import Path
import runpy
import sys
import tempfile
from types import SimpleNamespace as Record
import unittest
from unittest.mock import Mock, patch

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
        self.report = Mock()

    def plan(self):
        return worker["preview"](self.cache, "trixie", self.report)[0]

    def test_hash_and_confirmation(self):
        old = self.plan()
        self.apt.candidate.sha256 = "b" * 64
        new = self.plan()
        self.assertNotEqual(old["plan"], new["plan"])
        with self.assertRaisesRegex(Refused, "changed"):
            worker["apply"](self.cache, new, set(), old, self.report)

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
                worker["verify_modules"]({"test"}, "2.3.0-1", self.report)
            with patch("builtins.print"), self.assertRaisesRegex(Refused, "install"):
                worker["check_dpkg"]("install")


class PackageProgressTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        directory = Path(temp.name)
        self.status = directory / "packages.json"
        self.progress = directory / "packages-progress.json"
        self.ns = worker["main"].__globals__
        self.enterContext(patch.dict(self.ns, DIRECTORY=directory, STATUS=self.status,
                                     PROGRESS=self.progress, REBOOT=directory / "reboot"))
        self.request = dict(state="installing", plan="abc", progress=dict(
            stage="refresh", startedAt="2027-01-01T10:00:00.123456789Z"),
            packages=[dict(name="zfs-dkms", current="1", version="2", zfs=True)])
        self.ns["save"](self.request)
        self.report = self.ns["Progress"](self.request)

    def test_download(self):
        download = self.ns["DownloadProgress"](self.report)
        download.total_bytes = 0
        self.assertTrue(download.pulse(None))
        self.assertNotIn("percent", self.report.current)
        download.total_bytes = 500
        download.current_bytes = 124
        self.assertTrue(download.pulse(None))
        self.assertEqual(self.report.current["percent"], 24)
        self.assertEqual(self.report.current["stage"], "download")
        self.assertEqual(self.report.current["startedAt"], self.request["progress"]["startedAt"])
        with patch.dict(self.ns, save=Mock(side_effect=OSError("full"))):
            self.report("install")
            self.assertTrue(download.pulse(None))
        self.assertEqual(json.loads(self.status.read_text()), self.request)

    def test_install_filters_status_and_resets_fields(self):
        install = self.ns["PackageInstallProgress"](self.report, self.request["packages"])
        self.addCleanup(install.write_stream.close)
        self.addCleanup(install.status_stream.close)
        install.start_update()
        install.status_change("zfs-dkms:amd64", 58.2, "Configuring zfs-dkms (private)")
        live = json.loads(self.progress.read_text())
        self.assertEqual(live["package"], "zfs-dkms")
        self.assertEqual(live["action"], "configure")
        self.assertEqual(live["percent"], 58)
        self.assertNotIn("private", self.progress.read_text())
        install.status_change("/private/file.deb", 50, "Unpacking private")
        self.assertNotIn("package", self.report.current)
        self.assertNotIn("action", self.report.current)
        self.report("modules", kernel="6.12.57+deb13-amd64")
        live = json.loads(self.progress.read_text())
        self.assertEqual(live["kernel"], "6.12.57+deb13-amd64")
        self.assertNotIn("percent", live)
        self.assertNotIn("package", live)
        self.report("verify")
        self.assertNotIn("kernel", json.loads(self.progress.read_text()))
        self.assertEqual(json.loads(self.status.read_text()), self.request)

    def test_failed_module_check_keeps_last_step(self):
        def run(request, report):
            self.ns["verify_modules"]({"6.12.57+deb13-amd64"}, "2", report)

        with patch.dict(self.ns, run=run), patch("subprocess.run", return_value=Record(returncode=1)):
            with patch("traceback.print_exc"):
                self.assertEqual(self.ns["main"](), 1)
        result = json.loads(self.status.read_text())
        self.assertEqual((result["state"], result["error"]), ("failed", "module"))
        self.assertEqual(result["progress"]["kernel"], "6.12.57+deb13-amd64")
        self.assertNotIn("plan", result)

    def test_only_confirmed_plan_is_applied(self):
        cache = Mock(required_download=0, required_space=0)
        cache.get.return_value = None
        plan = dict(self.request, held=0, checkedAt="2027-01-01T10:00:00Z")
        apply = self.ns["apply"]
        with self.assertRaises(self.ns["Refused"]):
            apply(cache, plan, set(), dict(self.request, plan="different"), self.report)
        cache.commit.assert_not_called()

    def test_commit_callbacks_and_verification(self):
        class Cache(dict):
            required_space = required_download = 0

            def commit(inner, *, fetch_progress, install_progress, allow_unauthenticated):
                self.assertIs(allow_unauthenticated, False)
                self.assertEqual(self.report.current["stage"], "download")
                self.installer = install_progress
                install_progress.start_update()
                install_progress.write_stream.write("pmstatus:zfs-dkms:87.0:Configuring zfs-dkms\n")
                install_progress.write_stream.flush()
                install_progress.update_interface()
                self.assertEqual(self.report.current["action"], "configure")
                return True

            def open(inner):
                self.assertEqual(self.report.current["stage"], "verify")

        cache = Cache({"zfs-dkms": Record(installed=Record(version="2"))})
        plan = dict(self.request, held=0, checkedAt="2027-01-01T10:00:00Z")
        with patch.dict(self.ns, check_dpkg=Mock()), patch("shutil.disk_usage", return_value=Record(free=2**32)):
            result = self.ns["apply"](cache, plan, set(), self.request, self.report)
        self.assertEqual(result["state"], "done")
        self.assertNotIn("progress", result)
        self.assertTrue(self.installer.write_stream.closed)
        self.assertTrue(self.installer.status_stream.closed)


if __name__ == "__main__":
    unittest.main()
