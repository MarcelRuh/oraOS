#!/usr/bin/env python3
"""Export a trusted, stopped Docker Compose project for the oraOS import dialog."""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


def docker(*args):
    return subprocess.run(
        ["docker", *args], check=True, stdout=subprocess.PIPE, text=True
    ).stdout.strip()


def require_stopped(project, volumes):
    if docker(*project, "ps", "-q"):
        raise ValueError("Bitte zuerst alle Dienste des Compose-Projekts anhalten.")
    for volume in volumes:
        if docker("ps", "-q", "--filter", "volume=" + volume):
            raise ValueError("Ein Volume wird noch von einem Container verwendet.")


def safe_source(raw):
    path = Path(raw)
    if not path.is_absolute() or path.is_symlink() or path.resolve(strict=True) != path:
        raise ValueError("Ein Datenpfad fehlt oder ist ein Verweis.")
    if not (path.is_dir() or path.is_file()):
        raise ValueError("Nur Ordner und normale Dateien lassen sich exportieren.")
    return path


def export(compose, output):
    compose = compose.resolve(strict=True)
    target = output.parent.resolve(strict=True) / output.name
    if target.exists() or target.is_symlink() or output.name in ("", ".", ".."):
        raise FileExistsError("Bitte ein neues Ziel wählen.")
    project = ["compose", "--profile", "*", "-f", str(compose)]
    require_stopped(project, [])
    # Resolve relative paths and env_file using Compose on the source machine.
    doc = json.loads(docker(*project, "config", "--format", "json"))
    if not doc.get("services") or doc.get("configs") or doc.get("secrets"):
        raise ValueError("Keine Dienste oder nicht unterstützte Secrets/Configs.")
    binds, copies, volumes = [], {}, set()
    for service in doc["services"].values():
        if "build" in service or "volumes_from" in service or not service.get("image"):
            raise ValueError("Nur Dienste mit fertigem Image und eigenen Mounts werden unterstützt.")
        for mount in service.get("volumes", []):
            kind, source = mount["type"], mount.get("source")
            if kind == "tmpfs":
                continue
            if not source:
                raise ValueError("Anonyme Volumes bitte zuerst explizit benennen.")
            if kind == "bind":
                if source in ("/etc/localtime", "/etc/timezone", "/usr/share/zoneinfo"):
                    continue
                path = safe_source(source)
                if (path == Path("/") or path.parts[1] in {
                    "etc", "run", "proc", "sys", "dev", "boot", "bin", "sbin",
                    "usr", "lib", "lib32", "lib64", "root",
                } or path.is_relative_to("/var/lib") or path.is_relative_to("/var/run")
                        or path.is_relative_to("/var/log") or "docker.sock" in str(path)):
                    raise ValueError("Systempfade sind nicht zulässig.")
                if set(mount.get("bind", {})) - {"create_host_path"}:
                    raise ValueError("Bind-Mount mit Sonderoptionen.")
                binds.append((path, mount))
            elif kind == "volume" and re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", source):
                definition = doc.get("volumes", {}).get(source, {})
                volume = definition.get("name", "")
                if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", volume) or mount.get("volume"):
                    raise ValueError("Volume-Name fehlt oder Sonderoptionen aktiv.")
                if volume in volumes:
                    if "volumes/" + source not in copies:
                        raise ValueError("Zwei Volume-Namen zeigen auf dasselbe Volume.")
                    continue
                info = json.loads(docker("volume", "inspect", volume))[0]
                if info.get("Driver") != "local" or info.get("Options"):
                    raise ValueError("Nur lokale Docker-Volumes ohne Treiberoptionen werden unterstützt.")
                volumes.add(volume)
                copies["volumes/" + source] = safe_source(info["Mountpoint"])
            else:
                raise ValueError("Unbekannter Mount-Typ.")
    # Keep nested or shared binds together, including all of a ZimaOS AppData directory.
    roots = []
    for path, mount in sorted(binds, key=lambda pair: len(pair[0].parts)):
        parent = path
        if path.is_relative_to("/DATA/AppData") and len(path.parts) >= 4:
            parent = Path(*path.parts[:4])
        root = next((r for r in roots if parent.is_relative_to(r)), None)
        if root is None:
            root = parent
            roots.append(root)
            copies[f"data/bind-{len(roots)}"] = root
        sub = path.relative_to(root)
        mount["source"] = "./" + str(Path(f"bind-{roots.index(root) + 1}") / sub)
    if any(target.is_relative_to(src) for src in copies.values()):
        raise ValueError("Das Ziel liegt in den Quelldaten.")
    require_stopped(project, volumes)
    raw = json.dumps(doc, ensure_ascii=False).encode()
    if len(raw) > 65536:
        raise ValueError("Die aufgelöste Compose-Datei überschreitet 64 KiB.")
    stage = Path(tempfile.mkdtemp(prefix=".oraos-export-", dir=target.parent))
    try:
        (stage / "compose.yaml").write_bytes(raw)
        for rel, source in copies.items():
            dest = stage / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            subprocess.run(["cp", "-a", "--", str(source), str(dest)], check=True)
        require_stopped(project, volumes)
        if os.path.lexists(target):
            raise FileExistsError("Das Ziel wurde inzwischen angelegt.")
        stage.rename(target)
    finally:
        if stage.exists():
            shutil.rmtree(stage)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("compose", type=Path)
    parser.add_argument("ziel", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    try:
        export(args.compose, args.ziel)
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as err:
        parser.exit(1, f"Export fehlgeschlagen: {err}\n")
    print("Export abgeschlossen. Das Paket enthält vertrauliche Daten. Bitte geschützt übertragen.")
