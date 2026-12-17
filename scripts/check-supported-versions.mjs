#!/usr/bin/env node
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const errors = [];
const fail = (message) => errors.push(message);

const file = async (p) => readFile(resolve(root, p), "utf8");
const versions = JSON.parse(await file("supported-versions.json"));
const lang = versions.languages;

const firstVersion = (text, label) => {
  const m = String(text).match(/(\d+(?:\.\d+)*)/);
  if (!m) {
    fail(`${label}: could not parse a version from "${text}"`);
    return null;
  }
  return m[1];
};

const samePrefix = (actual, expected, label) => {
  if (actual === null) return;
  const a = actual.split(".");
  const e = expected.split(".");
  for (let i = 0; i < e.length; i++) {
    if (a[i] !== e[i]) {
      fail(`${label}: declared ${actual}, supported-version floor is ${expected}`);
      return;
    }
  }
};

// Python: requires-python = ">=3.11"
const pyproject = await file("packages/sdk-python/pyproject.toml");
const pyMatch = pyproject.match(/^requires-python\s*=\s*">=([^"]+)"/m);
if (!pyMatch) fail("packages/sdk-python/pyproject.toml: requires-python lower bound not found");
else samePrefix(pyMatch[1], lang.python.minimum, "Python requires-python");

// Node/Bun SDK engines
const jsPkg = JSON.parse(await file("packages/sdk-js/package.json"));
const nodeEngine = jsPkg.engines?.node ?? "";
const bunEngine = jsPkg.engines?.bun ?? "";
const nodeMin = firstVersion(nodeEngine, "packages/sdk-js engines.node");
const bunMin = firstVersion(bunEngine, "packages/sdk-js engines.bun");
samePrefix(nodeMin, lang.node.minimum, "Node engines.node");
samePrefix(bunMin, lang.bun.minimum, "Bun engines.bun");

// PHP: require.php (^8.2, >=8.2, ...)
const composer = JSON.parse(await file("packages/sdk-php/composer.json"));
const phpConstraint = composer.require?.php ?? "";
const phpMin = firstVersion(phpConstraint, "packages/sdk-php composer require.php");
samePrefix(phpMin, lang.php.minimum, "PHP require.php");

// Rust: rust-version
const cargo = await file("packages/sdk-rust/Cargo.toml");
const rustMatch = cargo.match(/^rust-version\s*=\s*"([^"]+)"/m);
if (!rustMatch) fail("packages/sdk-rust/Cargo.toml: rust-version not found");
else samePrefix(rustMatch[1], lang.rust.minimum, "Rust rust-version");

// Go: go directive in go.mod
let goMod = "";
try {
  goMod = await file("packages/sdk-go/go.mod");
  const goMatch = goMod.match(/^go\s+([0-9.]+)/m);
  if (!goMatch) fail("packages/sdk-go/go.mod: go directive not found");
  else samePrefix(goMatch[1], lang.go.minimum, "Go go directive");
} catch {
  fail("packages/sdk-go/go.mod: missing (Go SDK not present)");
}

// Documentation must mention the supported-version table.
try {
  const doc = await file("docs/supported-versions.md");
  for (const [name, info] of Object.entries(lang)) {
    if (!doc.includes(info.minimum)) fail(`docs/supported-versions.md: missing ${name} minimum ${info.minimum}`);
  }
} catch {
  fail("docs/supported-versions.md: missing");
}

if (errors.length > 0) {
  console.error("Supported-version check failed:");
  for (const e of errors) console.error(`  - ${e}`);
  process.exit(1);
}
console.log(
  `Supported-version check passed (as of ${versions.asOf}): ` +
    `python ${lang.python.minimum}, node ${lang.node.minimum}, bun ${lang.bun.minimum}, ` +
    `php ${lang.php.minimum}, go ${lang.go.minimum}, rust ${lang.rust.minimum}`,
);
