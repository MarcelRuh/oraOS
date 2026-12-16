#!/usr/bin/env python3
"""Rauchtest gegen ein laufendes orad (Entwicklungsmodus oder Test-VM).

Spielt durch: Einrichtung, Anmeldung, Pool anlegen (Plan + Bestätigung),
Freigabe, App installieren, stoppen, starten, Protokoll, entfernen.

    scripts/dev/smoke.py http://127.0.0.1:8090 <datenverzeichnis>

Nur Standardbibliothek. Für HTTPS mit eigenem Zertifikat: --insecure.
"""
import argparse
import http.cookiejar
import json
import os
import ssl
import sys
import time
import urllib.error
import urllib.request


class Client:
    def __init__(self, base, insecure):
        self.base = base.rstrip("/")
        self.csrf = ""
        ctx = ssl.create_default_context()
        if insecure:
            ctx.check_hostname = False
            ctx.verify_mode = ssl.CERT_NONE
        self.op = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
            urllib.request.HTTPSHandler(context=ctx))

    def call(self, method, path, body=None, ok=(200, 201, 202, 204)):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(self.base + "/api/v1" + path, data=data, method=method)
        req.add_header("Origin", self.base)
        if data is not None:
            req.add_header("Content-Type", "application/json")
        if self.csrf:
            req.add_header("X-CSRF-Token", self.csrf)
        try:
            with self.op.open(req, timeout=60) as r:
                status, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, raw = e.code, e.read()
        if status not in ok:
            raise SystemExit(f"FEHLER {method} {path}: {status} {raw[:400]!r}")
        if not raw:
            return None
        try:
            return json.loads(raw)
        except ValueError:
            return raw

    def job(self, started, timeout=120):
        jid = started["jobId"]
        end = time.time() + timeout
        while time.time() < end:
            j = self.call("GET", f"/jobs/{jid}")
            if j["state"] in ("done", "failed", "cancelled"):
                if j["state"] != "done":
                    raise SystemExit(f"FEHLER Auftrag {jid}: {j}")
                return j
            time.sleep(0.3)
        raise SystemExit(f"FEHLER Auftrag {jid} hängt")


def step(msg):
    print(f"• {msg}", flush=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("base")
    ap.add_argument("datadir")
    ap.add_argument("--insecure", action="store_true")
    ap.add_argument("--app", default="jellyfin")
    ap.add_argument("--keep", action="store_true", help="App am Ende nicht entfernen")
    a = ap.parse_args()
    c = Client(a.base, a.insecure)

    step("Gesundheit")
    c.call("GET", "/health")
    c.csrf = c.call("GET", "/auth/csrf")["csrfToken"]
    setup = c.call("GET", "/setup")
    pw = "Sicheres-Testpasswort-42"
    if setup.get("needed", setup.get("required", True)):
        step("Einrichtung mit Code")
        with open(os.path.join(a.datadir, "setup-code"), encoding="utf-8") as f:
            code = f.read().split()[0]
        s = c.call("POST", "/setup", {"code": code, "name": "admin", "password": pw})
    else:
        step("Anmeldung")
        s = c.call("POST", "/auth/login", {"name": "admin", "password": pw})
    c.csrf = s["csrfToken"]

    step("Platten")
    disks = c.call("GET", "/disks")
    free = [d["byId"] for d in disks["disks"] if d.get("role") == "available" and d.get("byId")]
    pools = c.call("GET", "/pools")["pools"]
    pool = pools[0]["name"] if pools else None
    if not pool:
        if len(free) < 2:
            raise SystemExit(f"FEHLER: zu wenige freie Platten: {disks}")
        step(f"Pool anlegen mit {len(free[:2])} Platten (Plan)")
        plan = c.call("POST", "/plans", {"action": "pool.create", "pool": {"name": "daten", "disks": free[:2]}})
        started = c.call("POST", f"/plans/{plan['id']}/execute", {"confirm": plan["confirmText"]})
        c.job(started)
        pool = "daten"

    step("Ordner und Freigabe anlegen")
    shares = c.call("GET", "/shares")["shares"]
    if not any(x["name"] == "Filme" for x in shares):
        c.call("POST", "/datasets", {"pool": pool, "name": "filme"})
        c.call("POST", "/shares", {"name": "Filme", "dataset": f"{pool}/filme"})

    step("App-Store")
    cat = c.call("GET", "/apps/catalog")["apps"]
    print("  ", ", ".join(x["id"] for x in cat))
    app = next(x for x in cat if x["id"] == a.app)
    c.call("GET", f"/apps/catalog/{a.app}/icon")
    settings = {s["key"]: "Testwert-12345678" for s in app["settings"] if s["required"] and not s["default"]}
    step(f"{app['name']} installieren")
    c.job(c.call("POST", "/apps", {"catalogId": a.app, "pool": pool, "settings": settings}), timeout=600)
    got = c.call("GET", f"/apps/{a.app}")
    print("   Zustand:", got["state"], "Links:", [l["url"] for l in got["links"]])
    for act in ("stop", "start", "restart"):
        step(f"Aktion {act}")
        c.job(c.call("POST", f"/apps/{a.app}/actions", {"action": act}))
    step("Protokoll")
    print("  ", len(c.call("GET", f"/apps/{a.app}/logs?lines=20")["lines"]), "Zeilen")
    if a.keep:
        print("RAUCHTEST OK (App bleibt installiert)")
        return
    step("Entfernen (Daten bleiben)")
    c.job(c.call("DELETE", f"/apps/{a.app}"))
    if c.call("GET", "/apps")["apps"]:
        raise SystemExit("FEHLER: App noch in der Liste")
    step("Audit-Kette prüfen")
    v = c.call("GET", "/audit/verify")
    print("  ", v)
    print("RAUCHTEST OK")


if __name__ == "__main__":
    sys.exit(main())
