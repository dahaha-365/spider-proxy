#!/usr/bin/env node
import { createHash, createHmac } from "node:crypto";
import { readFile, readdir } from "node:fs/promises";
import { resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const protocolDir = resolve(root, "packages/protocol");
const errors = [];

function fail(message) {
  errors.push(message);
}

async function readJson(path) {
  const raw = await readFile(path, "utf8");
  return JSON.parse(raw);
}

function sha256(text) {
  return createHash("sha256").update(text, "utf8").digest("hex");
}

// 1. All JSON Schemas must parse and declare the 2020-12 dialect.
const schemaDir = resolve(protocolDir, "schemas");
const schemaFiles = (await readdir(schemaDir)).filter((f) => f.endsWith(".json")).sort();
for (const file of schemaFiles) {
  try {
    const schema = await readJson(resolve(schemaDir, file));
    if (schema.$schema !== "https://json-schema.org/draft/2020-12/schema") {
      fail(`${file}: expected JSON Schema draft 2020-12`);
    }
  } catch (err) {
    fail(`${file}: invalid JSON (${err.message})`);
  }
}

// 2. Error vectors must cover every code in error.schema.json.
const errorSchema = await readJson(resolve(schemaDir, "error.schema.json"));
const schemaCodes = errorSchema.properties.error.properties.code.enum;
const errorVectors = await readJson(resolve(protocolDir, "test-vectors/errors.json"));
const vectorCodes = errorVectors.errors.map((e) => e.code);
if (new Set(vectorCodes).size !== vectorCodes.length) fail("errors.json: duplicate codes");
for (const code of schemaCodes) {
  const entry = errorVectors.errors.find((e) => e.code === code);
  if (!entry) {
    fail(`errors.json: missing error code ${code}`);
    continue;
  }
  for (const key of ["httpStatus", "retryable", "canRetry", "canSwitchNode", "exception"]) {
    if (entry[key] === undefined) fail(`errors.json: ${code} missing ${key}`);
  }
}
for (const code of vectorCodes) {
  if (!schemaCodes.includes(code)) fail(`errors.json: unknown code ${code}`);
}
const errorMap = Object.fromEntries(errorVectors.errors.map((e) => [e.code, e]));

// 3. HMAC vectors must recompute exactly.
const hmacVectors = await readJson(resolve(protocolDir, "test-vectors/hmac.json"));
if (hmacVectors.version !== 1) fail("hmac.json: version must be 1");
for (const v of hmacVectors.vectors) {
  const bodySha = sha256(v.body);
  if (bodySha !== v.bodySha256) fail(`hmac.json ${v.id}: bodySha256 mismatch`);
  const canonical = ["SP1", v.method, v.path, v.timestamp, v.nonce, bodySha].join("\n");
  if (canonical !== v.canonical) fail(`hmac.json ${v.id}: canonical mismatch`);
  const signature = createHmac("sha256", v.secret).update(canonical, "utf8").digest("base64url");
  if (signature !== v.signature) fail(`hmac.json ${v.id}: signature mismatch`);
  if (signature.includes("=")) fail(`hmac.json ${v.id}: signature must not be padded`);
}

// 4. Retry vectors must match the retry rules in scheduler/retry.md.
const retryVectors = await readJson(resolve(protocolDir, "test-vectors/retry.json"));
function expectedRetry(c) {
  const replaySafe = retryVectors.config.retryableMethods.includes(c.method.toUpperCase()) || c.idempotent === true;
  if (c.attempt >= c.maxAttempts) return false;
  if (c.deadlineExceeded) return false;
  if (c.outcome.kind === "gateway_error") {
    const info = errorMap[c.outcome.code];
    if (!info) {
      fail(`retry.json ${c.id}: unknown error code ${c.outcome.code}`);
      return false;
    }
    return replaySafe && info.retryable === true && info.canRetry === true;
  }
  if (c.outcome.kind === "target_status") {
    return replaySafe && retryVectors.config.retryableStatuses.includes(c.outcome.status);
  }
  return false;
}
for (const c of retryVectors.cases) {
  const actual = expectedRetry(c);
  if (actual !== c.expected) fail(`retry.json ${c.id}: expected ${c.expected}, rules give ${actual}`);
}
for (const c of retryVectors.backoffCases) {
  let base = Math.min(c.backoffMaxMs, c.backoffBaseMs * 2 ** (c.attempt - 1));
  const delay = c.jitter ? Math.floor(c.rng * base) : base;
  if (delay !== c.expectedMs) fail(`retry.json ${c.id}: backoff expected ${c.expectedMs}, rules give ${delay}`);
}

// 5. Scheduler vectors: unique ids and required fields per kind.
const schedulerVectors = await readJson(resolve(protocolDir, "test-vectors/scheduler.json"));
if (schedulerVectors.version !== 1) fail("scheduler.json: version must be 1");
const ids = new Set();
for (const c of schedulerVectors.cases) {
  if (ids.has(c.id)) fail(`scheduler.json: duplicate id ${c.id}`);
  ids.add(c.id);
  if (!c.strategy && !["policy_match", "health", "scoring", "eligibility"].includes(c.kind)) {
    fail(`scheduler.json ${c.id}: missing strategy`);
  }
}

// 6. Config fixture sanity.
const fixtureExpected = await readJson(resolve(root, "tests/fixtures/config/expected.json"));
if (fixtureExpected.config.version !== 1) fail("tests/fixtures/config/expected.json: version must be 1");
if (!Array.isArray(fixtureExpected.nodes) || fixtureExpected.nodes.length === 0) {
  fail("tests/fixtures/config/expected.json: nodes missing");
}

if (errors.length > 0) {
  console.error("Protocol validation failed:");
  for (const e of errors) console.error(`  - ${e}`);
  process.exit(1);
}
console.log(
  `Protocol validation passed: ${schemaFiles.length} schemas, ${errorVectors.errors.length} error codes, ` +
    `${hmacVectors.vectors.length} HMAC vectors, ${retryVectors.cases.length} retry cases, ${schedulerVectors.cases.length} scheduler vectors`,
);
