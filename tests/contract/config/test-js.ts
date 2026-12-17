import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parse as parseYaml } from "yaml";
import {
  ConfigError,
  normalizeConfig,
  resolveConfig,
} from "../../../packages/sdk-js/src/index.ts";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const fixtureDir = resolve(repoRoot, "tests/fixtures/config");
const read = (name: string): string => readFileSync(resolve(fixtureDir, name), "utf8");

const configRaw = parseYaml(read("spider-proxy.yaml"));
const nodesRaw = parseYaml(read("nodes.yaml"));
const policiesRaw = parseYaml(read("policies.yaml"));
const expected = JSON.parse(read("expected.json"));

const normalized = normalizeConfig(configRaw, nodesRaw, policiesRaw);
assert.deepEqual(normalized, expected);
const resolved = resolveConfig(configRaw, nodesRaw, policiesRaw);
assert.deepEqual(resolved, expected);
assert.equal(normalized.config.auth.secret, null);
assert.equal(normalized.config.auth.keyId, "test-key");

const noPolicies = normalizeConfig({
  version: 1,
  client: { timeoutMs: 12000, maxRetries: 3, strategy: "random" },
  auth: { keyId: "k" },
});
assert.deepEqual(noPolicies.policyDefaults, {
  strategy: "random",
  timeoutMs: 12000,
  maxRetries: 3,
  affinity: false,
});
assert.deepEqual(noPolicies.policies, []);

let invalidRejected = 0;
for (const bad of [null, { version: 2, auth: { keyId: "k" } }, { version: 1, auth: { keyId: "" } }]) {
  assert.throws(() => normalizeConfig(bad), ConfigError);
  invalidRejected += 1;
}
console.log("contract config (js): normalized fixture matches expected.json; " + String(invalidRejected) + " invalid inputs rejected");
