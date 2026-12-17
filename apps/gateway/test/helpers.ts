import type { GatewayConfig } from "../src/config/env";
import { loadConfig } from "../src/config/env";
import { GatewayError } from "../src/core/error-mapper";
import type { ResolvedAddress, DnsResolver } from "../src/security/dns-resolver";
import { DnsResolutionError } from "../src/security/dns-resolver";
import { isBlockedIp } from "../src/security/ip-classifier";
import type { HttpApiEvent } from "../src/handler";
import type { TargetRequest, TargetResponse, Transport } from "../src/transport/undici-client";

export type HttpEventInput = Parameters<typeof makeEvent>[0];

export function testConfig(overrides: Partial<GatewayConfig> = {}, env: Record<string, string> = {}): GatewayConfig {
  const base = loadConfig({
    SP_AUTH_KEY_ID: "test-key",
    SP_AUTH_SECRET: "test-secret",
    ...env,
  });
  return {
    ...base,
    allowedPorts: overrides.allowedPorts ?? [80, 443, 8080, 9000],
    ...overrides,
    auth: overrides.auth ?? base.auth,
  };
}

export function makeEvent(input: {
  method?: string;
  path?: string;
  headers?: Record<string, string>;
  body?: string | null;
  isBase64Encoded?: boolean;
}): HttpApiEvent {
  const method = input.method ?? "POST";
  const path = input.path ?? "/v1/proxy";
  return {
    version: "2.0",
    rawPath: path,
    headers: input.headers ?? {},
    body: input.body ?? null,
    isBase64Encoded: input.isBase64Encoded ?? false,
    requestContext: { http: { method, path } },
  };
}

/** Resolver for tests: maps hostnames to fixed addresses, records calls. */
export class FakeResolver implements DnsResolver {
  calls: string[] = [];
  constructor(private readonly map: Record<string, ResolvedAddress[] | Error> = {}) {}

  async resolve(hostname: string): Promise<ResolvedAddress[]> {
    this.calls.push(hostname);
    const value = this.map[hostname];
    if (value instanceof Error) throw value;
    if (value) return value;
    if (hostname === "target.test") return [{ address: "127.0.0.1", family: 4 }];
    throw new DnsResolutionError("DNS resolution failed (ENOTFOUND)");
  }
}

/** Classifier that allows loopback only (for local integration servers). */
export function testClassifier(ip: string): boolean {
  if (ip === "127.0.0.1") return false;
  return isBlockedIp(ip);
}

export class FakeTransport implements Transport {
  calls: TargetRequest[] = [];
  constructor(private readonly handler: (req: TargetRequest) => TargetResponse | Promise<TargetResponse>) {}

  async request(req: TargetRequest): Promise<TargetResponse> {
    this.calls.push(req);
    return this.handler(req);
  }
}

export function textResponse(
  statusCode: number,
  body: string,
  headers: Record<string, string | string[]> = { "content-type": "text/plain" },
): TargetResponse {
  const normalized: Record<string, string[]> = {};
  for (const [k, v] of Object.entries(headers)) {
    normalized[k.toLowerCase()] = Array.isArray(v) ? v : [v];
  }
  return { statusCode, headers: normalized, body: Buffer.from(body, "utf8") };
}

export function parseBody(res: { body: string; isBase64Encoded: boolean }): Buffer {
  return res.isBase64Encoded ? Buffer.from(res.body, "base64") : Buffer.from(res.body, "utf8");
}

export function expectGatewayError(fn: () => unknown, code: string): void {
  try {
    fn();
  } catch (err) {
    if (!(err instanceof GatewayError)) throw new Error(`expected GatewayError, got ${String(err)}`);
    if (err.code !== code) throw new Error(`expected ${code}, got ${err.code}: ${err.message}`);
    return;
  }
  throw new Error(`expected GatewayError ${code} but no error was thrown`);
}
