#!/usr/bin/env bash
# Basic dependency license inventory/check. Uses available ecosystem tooling.
set -u
cd "$(dirname "$0")/.."

STATUS=0
ALLOWED='["MIT","ISC","Apache-2.0","BSD-2-Clause","BSD-3-Clause","0BSD","Unlicense","CC0-1.0","GPL-3.0","GPL-3.0-only","GPL-3.0-or-later","LGPL-2.1","LGPL-3.0","MPL-2.0","Python-2.0","PSF-2.0","BlueOak-1.0.0","Apache-2.0 WITH LLVM-exception","Zlib","WTFPL","CC-BY-4.0","BSD-3-Clause-Clear","Artistic-2.0"]'

echo "==> Project license"
if grep -q "GNU GENERAL PUBLIC LICENSE" LICENSE && grep -q "Version 3" LICENSE; then
  echo "OK: LICENSE is GPL-3.0 (original project license preserved)"
else
  echo "WARN: LICENSE does not look like GPL-3.0; review license obligations before release"
fi

echo "==> Node dependencies"
if [ -f pnpm-lock.yaml ] && command -v pnpm >/dev/null && command -v node >/dev/null; then
  TMP_JSON="$(mktemp)"
  if pnpm licenses list --json > "$TMP_JSON" 2>/dev/null; then
    node - "$TMP_JSON" "$ALLOWED" <<'NODE'
const fs = require("node:fs");
const data = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
const allowed = new Set(JSON.parse(process.argv[3]));
let bad = [];
for (const [license, entries] of Object.entries(data)) {
  const packages = Array.isArray(entries) ? entries : [];
  if (license === "Unknown" || !allowed.has(license)) {
    bad.push(`${license}: ${packages.slice(0, 8).map((p) => p.name + "@" + p.versions).join(", ")}${packages.length > 8 ? " ..." : ""}`);
  }
}
if (bad.length > 0) {
  console.error("Disallowed or unknown Node dependency licenses:");
  for (const line of bad) console.error("  - " + line);
  process.exit(1);
}
console.log(`OK: Node dependency licenses are within the allowlist (${Object.keys(data).length} license types)`);
NODE
    if [ $? -ne 0 ]; then STATUS=1; fi
  else
    echo "SKIP: pnpm licenses list failed (run pnpm install first)"
  fi
  rm -f "$TMP_JSON"
else
  echo "SKIP: pnpm/node not available"
fi

echo "==> Python dependencies"
if command -v uv >/dev/null && [ -d .venv ]; then
  uv run python - "$ALLOWED" <<'PY'
import json, sys
from importlib.metadata import distributions
allowed = set(json.loads(sys.argv[1]))
bad = []
seen = set()
for dist in distributions():
    name = dist.metadata.get("Name")
    if not name:
        continue
    key = name.lower()
    if key in seen:
        continue
    seen.add(key)
    expr = (dist.metadata.get("License-Expression") or "").strip()
    if expr and expr not in allowed:
        bad.append((name, expr))
if bad:
    print("Review Python dependency license expressions:")
    for name, expr in sorted(bad):
        print(f"  - {name}: {expr}")
else:
    print(f"OK: Python dependency license expressions are within the allowlist ({len(seen)} packages)")
PY
else
  echo "SKIP: uv venv not available"
fi

echo "==> Rust dependencies"
if command -v cargo >/dev/null && [ -f Cargo.lock ]; then
  echo "NOTE: review Rust crate licenses with 'cargo metadata' / cargo-license before publishing (automated check not configured)."
else
  echo "SKIP: cargo/Cargo.lock not available"
fi

echo "==> Go dependencies"
if command -v go >/dev/null && [ -f packages/sdk-go/go.mod ]; then
  echo "NOTE: review Go module licenses with 'go-licenses report ./...' before publishing (automated check not configured)."
else
  echo "SKIP: go/packages/sdk-go not available"
fi

echo "==> PHP dependencies"
if command -v composer >/dev/null && command -v php >/dev/null && [ -f packages/sdk-php/composer.lock ]; then
  echo "NOTE: run 'composer --working-dir=packages/sdk-php licenses' for the PHP dependency inventory."
else
  echo "SKIP: php/composer not available"
fi

exit $STATUS
