import { readFile } from "node:fs/promises";
import { randomBytes } from "node:crypto";
import { resolve } from "node:path";
import { buildAuthHeaders } from "../../apps/gateway/src/auth/hmac";
import {
  DEPLOYMENT_DIR,
  boolFlag,
  isMain,
  parseCliArgs,
  stringFlag,
} from "./lib";
import type { EndpointNode, EndpointsFile } from "./collect-endpoints";

export interface SmokeCheck {
  name: string;
  ok: boolean;
  detail: string;
}

export interface NodeSmokeResult {
  nodeId: string;
  region: string;
  endpoint: string;
  ok: boolean;
  checks: SmokeCheck[];
}

export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;

export interface SmokeOptions {
  targetUrl?: string;
  keyId?: string;
  secret?: string;
  fetchFn?: FetchLike;
  timeoutMs?: number;
  nowSeconds?: () => number;
}

async function readJsonSafe(res: Response): Promise<unknown> {
  try {
    return await res.json();
  } catch {
    return null;
  }
}

export async function smokeTestNode(node: EndpointNode, options: SmokeOptions = {}): Promise<NodeSmokeResult> {
  const fetchFn = options.fetchFn ?? ((input, init) => fetch(input, init));
  const timeoutMs = options.timeoutMs ?? 20_000;
  const checks: SmokeCheck[] = [];

  const getCheck = async (name: string, path: string): Promise<{ res: Response | null; body: unknown }> => {
    try {
      const res = await fetchFn(`${node.endpoint}${path}`, {
        method: "GET",
        signal: AbortSignal.timeout(timeoutMs),
      });
      const body = await readJsonSafe(res);
      return { res, body };
    } catch (err) {
      checks.push({ name, ok: false, detail: err instanceof Error ? err.message : String(err) });
      return { res: null, body: null };
    }
  };

  const health = await getCheck("health", "/health");
  if (health.res) {
    const ok = health.res.status === 200 && (health.body as { status?: string } | null)?.status === "ok";
    checks.push({ name: "health", ok, detail: `status=${health.res.status}` });
  }

  const caps = await getCheck("capabilities", "/v1/capabilities");
  if (caps.res) {
    const ok = caps.res.status === 200 && (caps.body as { protocolVersion?: string } | null)?.protocolVersion === "1";
    checks.push({ name: "capabilities", ok, detail: `status=${caps.res.status}` });
  }

  if (options.keyId && options.secret) {
    const body = JSON.stringify({
      url: options.targetUrl ?? "https://example.com/",
      method: "GET",
      headers: { "user-agent": "SpiderProxySmoke/1.0" },
      body: null,
      options: { timeoutMs: 15000, followRedirects: true, maxRedirects: 5, maxResponseBytes: 1_048_576 },
    });
    const timestamp = Math.floor((options.nowSeconds ?? (() => Date.now() / 1000))());
    const auth = buildAuthHeaders({
      keyId: options.keyId,
      secret: options.secret,
      method: "POST",
      path: "/v1/proxy",
      timestamp,
      nonce: randomBytes(16).toString("hex"),
      body,
    });
    try {
      const res = await fetchFn(`${node.endpoint}/v1/proxy`, {
        method: "POST",
        headers: { ...auth, "Content-Type": "application/json" },
        body,
        signal: AbortSignal.timeout(timeoutMs + 1000),
      });
      const errorCode = res.headers.get("x-sp-error-code");
      const requestId = res.headers.get("x-sp-request-id");
      const ok = !errorCode && res.status >= 200 && res.status < 600 && Boolean(requestId);
      let detail = `status=${res.status}`;
      if (errorCode) {
        const parsed = (await readJsonSafe(res)) as { error?: { code?: string; message?: string } } | null;
        detail = `gateway error ${errorCode}${parsed?.error?.message ? ": " + parsed.error.message : ""}`;
      }
      checks.push({ name: "proxy", ok, detail });
    } catch (err) {
      checks.push({ name: "proxy", ok: false, detail: err instanceof Error ? err.message : String(err) });
    }
  } else {
    checks.push({ name: "proxy", ok: true, detail: "skipped (SP_AUTH_KEY_ID/SP_AUTH_SECRET not set)" });
  }

  return {
    nodeId: node.id,
    region: node.region,
    endpoint: node.endpoint,
    ok: checks.every((c) => c.ok),
    checks,
  };
}

export async function loadEndpointsFile(path: string): Promise<EndpointsFile> {
  const raw = await readFile(path, "utf8");
  const parsed = JSON.parse(raw) as EndpointsFile;
  if (parsed.version !== 1 || !Array.isArray(parsed.nodes)) {
    throw new Error(`Invalid endpoints file: ${path}`);
  }
  return parsed;
}

async function main(): Promise<void> {
  const { flags } = parseCliArgs(process.argv.slice(2));
  const stage = stringFlag(flags, "stage") ?? process.env.STAGE ?? "dev";
  const dryRun = boolFlag(flags, "dry-run");
  const endpointsPath = resolve(stringFlag(flags, "endpoints") ?? resolve(DEPLOYMENT_DIR, `endpoints.${stage}.json`));

  let endpoints: EndpointsFile;
  try {
    endpoints = await loadEndpointsFile(endpointsPath);
  } catch (err) {
    console.error(`Unable to read endpoints file ${endpointsPath}: ${err instanceof Error ? err.message : String(err)}`);
    process.exitCode = 1;
    return;
  }
  if (endpoints.nodes.length === 0) {
    console.error("No nodes found in endpoints file");
    process.exitCode = 1;
    return;
  }
  if (dryRun) {
    for (const node of endpoints.nodes) {
      console.log(`[dry-run] ${node.id} (${node.region}): GET /health, GET /v1/capabilities${process.env.SP_AUTH_KEY_ID ? ", signed POST /v1/proxy" : ""}`);
    }
    return;
  }

  const keyId = process.env.SP_AUTH_KEY_ID;
  const secret = process.env.SP_AUTH_SECRET;
  const targetUrl = stringFlag(flags, "target") ?? process.env.SMOKE_TARGET_URL ?? "https://example.com/";
  const results: NodeSmokeResult[] = [];
  for (const node of endpoints.nodes) {
    const result = await smokeTestNode(node, { keyId, secret, targetUrl });
    results.push(result);
    console.log(`${result.ok ? "PASS" : "FAIL"} ${result.nodeId} (${result.region}) ${result.endpoint}`);
    for (const check of result.checks) {
      console.log(`  ${check.ok ? "ok  " : "FAIL"} ${check.name}: ${check.detail}`);
    }
  }
  const failed = results.filter((r) => !r.ok);
  console.log(`\nSmoke test summary: ${results.length - failed.length} passed, ${failed.length} failed`);
  if (failed.length > 0) process.exitCode = 1;
}

if (isMain(import.meta.url)) {
  await main();
}
