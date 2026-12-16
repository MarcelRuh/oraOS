#!/usr/bin/env python3
"""Prüft alle app.yaml im eingebauten Katalog gegen catalog/schema/app.schema.json.

Die strengen Regeln (Compose-Prüfung, Platzhalter, Ports) testet orad selbst
(go test ./internal/apps/). Dieses Skript hält nur Schema und Katalog im
Gleichklang. Braucht python3-jsonschema und python3-yaml.
"""
import glob
import json
import os
import sys

try:
    import jsonschema
    import yaml
except ImportError:
    print("Hinweis: python3-jsonschema/python3-yaml fehlen – Katalog-Schema-Prüfung übersprungen.")
    sys.exit(0)

root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
with open(os.path.join(root, "catalog", "schema", "app.schema.json"), encoding="utf-8") as f:
    validator = jsonschema.Draft202012Validator(json.load(f))

files = sorted(glob.glob(os.path.join(root, "backend", "internal", "apps", "catalog", "*", "app.yaml")))
bad = 0
for path in files:
    with open(path, encoding="utf-8") as f:
        doc = yaml.safe_load(f)
    for err in validator.iter_errors(doc):
        bad += 1
        print(f"{os.path.relpath(path, root)}: {list(err.absolute_path)}: {err.message}")
print(f"Katalog: {len(files)} App(s), {bad} Fehler")
sys.exit(1 if bad or not files else 0)
