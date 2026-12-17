import assert from "node:assert/strict";
import { parse as parseYaml } from "yaml";
import { readJson, readText, repoFile, test } from "./harness.ts";
import {
  ConfigError,
  loadConfigFile,
  loadConfigFileSync,
  normalizeConfig,
  normalizeNodesConfig,
  resolveConfig,
  resolveSecret,
} from "../src/index.ts";

function fixtureInputs(): { configRaw: any; nodesRaw: any; policiesRaw: any; expected: any } {
  const configRaw = parseYaml(readText("tests/fixtures/config/spider-proxy.yaml"));
  const nodesRaw = parseYaml(readText("tests/fixtures/config/nodes.yaml"));
  const policiesRaw = parseYaml(readText("tests/fixtures/config/policies.yaml"));
  const expected = readJson("tests/fixtures/config/expected.json");
  return { configRaw, nodesRaw, policiesRaw, expected };
}

test("config: normalizeConfig matches tests/fixtures/config/expected.json exactly", () => {
  const { configRaw, nodesRaw, policiesRaw, expected } = fixtureInputs();
  const normalized = normalizeConfig(configRaw, nodesRaw, policiesRaw);
  assert.deepEqual(normalized, expected);
  const resolved = resolveConfig(configRaw, nodesRaw, policiesRaw);
  assert.deepEqual(resolved, expected);
});

test("config: loadConfigFile / loadConfigFileSync resolve fixture files relative to config", async () => {
  const { expected } = fixtureInputs();
  const configPath = repoFile("tests/fixtures/config/spider-proxy.yaml");
  const syncBundle = loadConfigFileSync(configPath);
  assert.deepEqual(syncBundle, expected);
  const asyncBundle = await loadConfigFile(configPath);
  assert.deepEqual(asyncBundle, expected);
});

test("config: no policies file uses client defaults and empty policies", () => {
  const bundle = normalizeConfig({
    version: 1,
    client: { timeoutMs: 12345, maxRetries: 4, strategy: "round_robin" },
    auth: { keyId: "k" },
  });
  assert.deepEqual(bundle.policyDefaults, {
    strategy: "round_robin",
    timeoutMs: 12345,
    maxRetries: 4,
    affinity: false,
  });
  assert.deepEqual(bundle.policies, []);
  assert.deepEqual(bundle.nodes, []);
  assert.equal(bundle.config.auth.secretEnv, "SPIDER_PROXY_SECRET");
  assert.equal(bundle.config.auth.secret, null);
  assert.equal(bundle.config.nodesFile, null);
  assert.equal(bundle.config.policiesFile, null);
});

test("config: invalid configuration raises ConfigError", () => {
  assert.throws(() => normalizeConfig(null), ConfigError);
  assert.throws(() => normalizeConfig({ version: 2, auth: { keyId: "k" } }), ConfigError);
  assert.throws(() => normalizeConfig({ version: 1 }), ConfigError);
  assert.throws(() => normalizeConfig({ version: 1, auth: { keyId: "" } }), ConfigError);
  assert.throws(
    () => normalizeConfig({ version: 1, auth: { keyId: "k" }, client: { strategy: "bogus" } }),
    ConfigError,
  );
  assert.throws(
    () => normalizeNodesConfig({ version: 1, nodes: [{ id: "a", endpoint: "https://a" }, { id: "a", endpoint: "https://b" }] }),
    ConfigError,
  );
  assert.throws(() => normalizeNodesConfig({ version: 2, nodes: [] }), ConfigError);
  assert.throws(
    () =>
      normalizeConfig(
        { version: 1, auth: { keyId: "k" } },
        { version: 1, nodes: [{ id: "a", endpoint: "https://a" }] },
        { version: 1, policies: [{ domain: "example.com", match: "prefix" }] },
      ),
    ConfigError,
  );
  assert.throws(
    () =>
      normalizeConfig(
        { version: 1, auth: { keyId: "k" } },
        undefined,
        { version: 1, policies: [{ domain: "example.com", timeoutMs: 99999 }] },
      ),
    ConfigError,
  );
  assert.throws(() => loadConfigFileSync(repoFile("tests/fixtures/config/does-not-exist.yaml")), ConfigError);
});

test("config: secret resolution precedence and literal secret preserved", () => {
  const literal = normalizeConfig({ version: 1, auth: { keyId: "k", secret: "literal-secret" } });
  assert.equal(literal.config.auth.secret, "literal-secret");
  assert.equal(resolveSecret(literal.config, { env: {} }), "literal-secret");

  const envBundle = normalizeConfig({ version: 1, auth: { keyId: "k", secretEnv: "MY_SECRET" } });
  assert.equal(envBundle.config.auth.secret, null);
  assert.equal(resolveSecret(envBundle.config, { env: { MY_SECRET: "from-env" } }), "from-env");
  assert.equal(resolveSecret(envBundle.config, { env: {}, secret: "override" }), "override");
  assert.equal(resolveSecret(envBundle.config, { env: {} }), null);
});
