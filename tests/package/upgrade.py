"""Nur im Wegwerf-Container aus upgrade.sh. Update und Rücksicherung mit echten Testdateien."""
import json
import os
import secrets
import subprocess as sp
import sys
import time
from contextlib import contextmanager
from pathlib import Path

import requests


def check_version(version):
    assert sp.check_output(["dpkg-query", "-W", "-f=${Version}", "oraos"], text=True) == version
    assert sp.check_output(["/usr/sbin/orad", "-version"], text=True).split()[1] == version


@contextmanager
def server(setup=False):
    base = "http://127.0.0.1:8123"
    args = ["/usr/sbin/orad", "-dev", "-listen", "127.0.0.1:8123", "-tls=false",
            "-redirect=", "-data-dir", str(data)]
    with sp.Popen(args, stdout=sp.DEVNULL, stderr=sp.DEVNULL) as proc, requests.Session() as session:
        def api(method, path, **kwargs):
            result = session.request(method, base + "/api/v1" + path, timeout=60, **kwargs)
            result.raise_for_status()
            return result.json() if "json" in result.headers["Content-Type"] else result.content

        try:
            for _ in range(150):
                if proc.poll() is not None:
                    raise RuntimeError("orad beim Start beendet")
                try:
                    csrf = api("GET", "/auth/csrf")["csrfToken"]
                    break
                except requests.ConnectionError:
                    time.sleep(.1)
            else:
                raise TimeoutError("orad nicht erreichbar")
            session.headers.update({"Origin": base, "X-CSRF-Token": csrf})
            login = dict(name="admin", password=password)
            if setup:
                login["code"] = (data / "setup-code").read_text().split()[0]
            auth = api("POST", "/setup" if setup else "/auth/login", json=login)
            session.headers["X-CSRF-Token"] = auth["csrfToken"]
            yield api
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=15)
            except sp.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise


def action(api, name, **fields):
    api("POST", "/file-sync/" + name, json=dict(revision=plan["revision"], **fields))
    for _ in range(300):
        status = api("GET", "/file-sync")["status"]
        if status["phase"] == ("ready" if name == "preview" else "done"):
            return status
        if status["phase"] in ("error", "cancelled"):
            raise RuntimeError(name, status["phase"], status.get("message"))
        time.sleep(.1)
    raise TimeoutError(name)


def upgrade():
    config = [Path("/etc/network/interfaces"), Path("/etc/default/orad"), Path("/etc/samba/smb.conf")]
    config[0].parent.mkdir(exist_ok=True)
    config[0].write_text("auto lo\niface lo inet loopback\n")
    for path in config:
        with path.open("a") as out:
            out.write("\n# oraOS upgrade test\n")
    before = [path.read_bytes() for path in config]
    updater = Path("/usr/lib/oraos/oraos-update").read_text()
    Path("test-update").write_text(updater.replace("/usr/share/oraos/release.pub", "/tmp/check/test.pub"))
    Path(f"oraos_{new}_amd64.deb").rename("pending.deb")
    print("Debian ohne systemd. Der Test startet orad nach dem Paketwechsel selbst.")
    sp.run(["sh", "./test-update"], env=dict(os.environ, ORAOS_UPDATE_DIR=str(Path.cwd())), check=True)
    result = json.loads(Path("result.json").read_text())
    assert result["state"] == "done" and result["version"] == new
    assert not any(Path.cwd().glob("pending.*")), "Update-Dateien nicht aufgeräumt"
    check_version(new)
    assert before == [path.read_bytes() for path in config], "Konfiguration geändert"


if __name__ == "__main__":
    if not Path("/.dockerenv").exists() or Path.cwd() != Path("/tmp/check") or not __debug__:
        sys.exit("Nur über tests/package/upgrade.sh aufrufen")
    old, new = sys.argv[1:]
    data = Path.cwd() / "data"
    root = data / "devfs/DATA"
    password, phrase = (secrets.token_urlsafe(27) + "Aa9!" for _ in range(2))
    content = secrets.token_bytes(128 * 1024)
    check_version(old)
    with server(setup=True) as api:
        for folder in ("source", "target", "restore"):
            (root / folder).mkdir(parents=True)
        (root / "source/test.bin").write_bytes(content)
        # Beim Spiegeln entsteht ein Eintrag im Wiederherstellungsverzeichnis.
        (root / "target/archive.bin").write_bytes(b"Archiv")
        plan = api("GET", "/file-sync")["plan"]
        plan.update(name="Archiv", source="/DATA/source", targets=["/DATA/target"], mode="mirror", catalog=True)
        plan = api("PUT", "/file-sync", json=plan)["plan"]
        action(api, "run", token=action(api, "preview")["token"])
        assert (root / "target/test.bin").read_bytes() == content
        entries = api("GET", "/file-sync/trash")["rows"]
        assert len(entries) == 1 and entries[0]["path"] == "archive.bin"
        backup = api("POST", "/system/backup", json=dict(passphrase=phrase))
        # Ein bloßer Neustart ohne Rücksicherung darf den Test nicht bestehen.
        api("PUT", "/file-sync", json=dict(plan, name="Nach der Sicherung"))

    upgrade()
    with server() as api:
        assert api("GET", "/file-sync")["plan"]["name"] == "Nach der Sicherung"
        print("Update, Konfiguration und Anmeldung geprüft")
        manifest = api("POST", "/system/restore", files={"file": ("test", backup)},
                       data=dict(passphrase=phrase, dryRun="false"))
        assert manifest["version"] == old
        assert manifest["syncEntries"] == 1 and not manifest["syncTruncated"]

    (root / "source/test.bin").unlink()
    with server() as api:
        plan = api("GET", "/file-sync")["plan"]
        assert plan["name"] == "Archiv" and plan["targets"] == ["/DATA/target"]
        assert plan["held"], "Zurückgespielter Plan darf nicht selbst starten"
        plan = api("PUT", "/file-sync", json=plan)["plan"]
        quota = api("GET", "/system/protection")
        assert quota["files"] == 1 and quota["stamp"] > 0
        restored = action(api, "recover", mode="folder", path=".", prefix=".", digest="",
                          stamp=quota["stamp"], target="/DATA/target", folder="/DATA/restore", confirm=True)
        assert restored["copies"] == 1
        assert [p.read_bytes() for p in (root / "restore").rglob("test.bin")] == [content]
        assert (root / "target/test.bin").read_bytes() == content
        api("POST", "/file-sync/restore", json=dict(revision=plan["revision"], token=entries[0]["id"]))
        assert (root / "target/archive.bin").read_bytes() == b"Archiv"
        print("System, Dateiliste und Datei der Vorversion wiederhergestellt und verglichen")
