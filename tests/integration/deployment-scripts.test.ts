import test from "node:test";
import assert from "node:assert/strict";
import { validateConfig } from "../../deployment/scripts/validate-config";
import {
  enabledRegions,
  parseCliArgs,
  type RegionsFile,
  type CommandRunner,
} from "../../deployment/scripts/lib";
import { runRegionAction } from "../../deployment/scripts/deploy-regions";
import { parseStackOutputs, collectEndpoints } from "../../deployment/scripts/collect-endpoints";
import { smokeTestNode } from "../../deployment/scripts/smoke-test";
import type { EndpointNode } from "../../deployment/scripts/collect-endpoints";

test("deployment config validates", async () => {
  const result = await validateConfig();
  assert.deepEqual(result.errors, []);
});

test("cli argument parsing supports flags with and without values", () => {
  const parsed = parseCliArgs(["--stage", "prod", "--dry-run", "--region=us-west-2", "positional"]);
  assert.deepEqual(parsed.flags, { stage: "prod", "dry-run": true, region: "us-west-2" });
  assert.deepEqual(parsed.positional, ["positional"]);
});

test("enabled regions are ordered by priority then id", () => {
  const file: RegionsFile = {
    version: 1,
    regions: [
      { id: "b", enabled: true, priority: 10, tags: [] },
      { id: "a", enabled: true, priority: 10, tags: [] },
      { id: "c", enabled: false, priority: 100, tags: [] },
      { id: "d", enabled: true, priority: 50, tags: [] },
    ],
  };
  assert.deepEqual(enabledRegions(file).map((r) => r.id), ["d", "a", "b"]);
});

test("region action runs sequentially, records failures and keeps success state", async () => {
  const calls: string[] = [];
  const runner: CommandRunner = async (_cmd, args) => {
    calls.push(args.join(" "));
    return args.includes("us-west-2")
      ? { exitCode: 1, stdout: "", stderr: "boom" }
      : { exitCode: 0, stdout: "ok", stderr: "" };
  };
  const results = await runRegionAction({
    action: "deploy",
    stage: "dev",
    regions: [
      { id: "us-east-1", enabled: true, priority: 100, tags: [] },
      { id: "us-west-2", enabled: true, priority: 90, tags: [] },
      { id: "eu-central-1", enabled: true, priority: 80, tags: [] },
    ],
    runner,
    log: () => {},
  });
  assert.equal(calls.length, 3);
  assert.deepEqual(calls[0], "deploy --stage dev --region us-east-1");
  assert.deepEqual(results.map((r) => [r.region, r.ok]), [
    ["us-east-1", true],
    ["us-west-2", false],
    ["eu-central-1", true],
  ]);
});

test("region action dry run never invokes the runner", async () => {
  let called = false;
  const runner: CommandRunner = async () => {
    called = true;
    return { exitCode: 0, stdout: "", stderr: "" };
  };
  const results = await runRegionAction({
    action: "remove",
    stage: "prod",
    regions: [{ id: "us-east-1", enabled: true, priority: 100, tags: [] }],
    runner,
    dryRun: true,
    log: () => {},
  });
  assert.equal(called, false);
  assert.equal(results[0]?.ok, true);
});

test("parseStackOutputs extracts the HTTP API endpoint", () => {
  assert.equal(
    parseStackOutputs([
      { OutputKey: "ServiceName", OutputValue: "spider-proxy-next" },
      { OutputKey: "HttpApiUrl", OutputValue: "https://abc.execute-api.us-east-1.amazonaws.com/" },
    ]),
    "https://abc.execute-api.us-east-1.amazonaws.com",
  );
  assert.equal(parseStackOutputs([{ OutputKey: "ServiceEndpoint", OutputValue: "https://x.example.com" }]), "https://x.example.com");
  assert.equal(parseStackOutputs([{ OutputKey: "Region", OutputValue: "us-east-1" }]), null);
  assert.equal(parseStackOutputs("not-an-array"), null);
});

test("collectEndpoints writes successful regions and reports failed regions", async () => {
  const runner: CommandRunner = async (_cmd, args) => {
    if (args.includes("us-west-2")) {
      return { exitCode: 1, stdout: "", stderr: "stack not found" };
    }
    return {
      exitCode: 0,
      stdout: JSON.stringify([
        { OutputKey: "HttpApiUrl", OutputValue: `https://api.${args[5]}.amazonaws.com` },
      ]),
      stderr: "",
    };
  };
  const result = await collectEndpoints({
    stage: "staging",
    regions: [
      { id: "us-east-1", enabled: true, priority: 100, tags: [] },
      { id: "us-west-2", enabled: true, priority: 90, tags: [] },
    ],
    runner,
    now: () => new Date("2026-01-01T00:00:00.000Z"),
    log: () => {},
  });
  assert.deepEqual(result.file, {
    version: 1,
    stage: "staging",
    generatedAt: "2026-01-01T00:00:00.000Z",
    nodes: [
      { id: "aws-us-east-1", region: "us-east-1", endpoint: "https://api.us-east-1.amazonaws.com", enabled: true, weight: 100 },
    ],
  });
  assert.equal(result.failures.length, 1);
  assert.equal(result.failures[0]?.region, "us-west-2");
});

test("smokeTestNode passes healthy endpoints and signed proxy calls", async () => {
  const seenHeaders: Record<string, string>[] = [];
  const fakeFetch = async (input: string, init?: RequestInit): Promise<Response> => {
    if (input.endsWith("/health")) {
      return new Response(JSON.stringify({ status: "ok", version: "1.0.0" }), { status: 200, headers: { "content-type": "application/json" } });
    }
    if (input.endsWith("/v1/capabilities")) {
      return new Response(JSON.stringify({ protocolVersion: "1", maxRequestBytes: 1, maxResponseBytes: 1, supportedMethods: [], legacyEnabled: true }), { status: 200 });
    }
    const headers = (init?.headers ?? {}) as Record<string, string>;
    seenHeaders.push(headers);
    return new Response("<html>ok</html>", { status: 200, headers: { "x-sp-request-id": "req_1", "content-type": "text/html" } });
  };
  const node: EndpointNode = { id: "aws-us-east-1", region: "us-east-1", endpoint: "https://api.example.test", enabled: true, weight: 100 };
  const result = await smokeTestNode(node, {
    fetchFn: fakeFetch,
    keyId: "test-key",
    secret: "test-secret",
    nowSeconds: () => 1700000000,
    targetUrl: "https://example.com/",
  });
  assert.equal(result.ok, true);
  assert.deepEqual(result.checks.map((c) => c.name), ["health", "capabilities", "proxy"]);
  assert.equal(seenHeaders.length, 1);
  const headers = seenHeaders[0]!;
  assert.equal(headers["X-SP-Key-Id"], "test-key");
  assert.equal(headers["X-SP-Version"], "1");
  assert.equal(headers["X-SP-Timestamp"], "1700000000");
  assert.match(headers["X-SP-Signature"] ?? "", /^[A-Za-z0-9_-]{43}$/);
  assert.match(headers["X-SP-Content-SHA256"] ?? "", /^[a-f0-9]{64}$/);
});

test("smokeTestNode fails on gateway error and skips proxy without credentials", async () => {
  const node: EndpointNode = { id: "n", region: "us-east-1", endpoint: "https://api.example.test", enabled: true, weight: 100 };
  const fakeFetch = async (input: string): Promise<Response> => {
    if (input.endsWith("/health")) return new Response(JSON.stringify({ status: "ok" }), { status: 200 });
    if (input.endsWith("/v1/capabilities")) return new Response(JSON.stringify({ protocolVersion: "1" }), { status: 200 });
    return new Response(JSON.stringify({ error: { code: "AUTH_FAILED", message: "bad signature", retryable: false } }), {
      status: 401,
      headers: { "x-sp-error-code": "AUTH_FAILED" },
    });
  };
  const failed = await smokeTestNode(node, { fetchFn: fakeFetch, keyId: "k", secret: "s" });
  assert.equal(failed.ok, false);
  assert.equal(failed.checks.find((c) => c.name === "proxy")?.ok, false);

  const skipped = await smokeTestNode(node, { fetchFn: fakeFetch });
  assert.equal(skipped.checks.find((c) => c.name === "proxy")?.detail.includes("skipped"), true);
});
