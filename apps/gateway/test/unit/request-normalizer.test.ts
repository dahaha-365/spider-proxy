import { describe, expect, it } from "vitest";
import { DEFAULT_LIMITS } from "../../src/config/limits";
import { normalizeProxyRequest } from "../../src/core/request-normalizer";
import { GatewayError } from "../../src/core/error-mapper";
import { expectGatewayError } from "../helpers";

function valid(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    url: "https://example.com/api",
    method: "POST",
    headers: { "content-type": "application/json" },
    body: { encoding: "base64", data: Buffer.from('{"a":1}').toString("base64") },
    options: { timeoutMs: 20000, followRedirects: true, maxRedirects: 5, maxResponseBytes: 4194304 },
    ...overrides,
  };
}

function expectCode(fn: () => unknown, code: string): void {
  expectGatewayError(fn, code);
}

describe("normalizeProxyRequest", () => {
  it("normalizes a valid request", () => {
    const req = normalizeProxyRequest(valid(), DEFAULT_LIMITS);
    expect(req.method).toBe("POST");
    expect(req.body?.toString()).toBe('{"a":1}');
    expect(req.options.timeoutMs).toBe(20000);
  });

  it("accepts null or empty bodies", () => {
    expect(normalizeProxyRequest(valid({ body: null }), DEFAULT_LIMITS).body).toBeNull();
    expect(normalizeProxyRequest(valid({ body: { encoding: "base64", data: "" } }), DEFAULT_LIMITS).body).toBeNull();
    expect(
      normalizeProxyRequest(valid({ method: "GET", body: null }), DEFAULT_LIMITS).body,
    ).toBeNull();
  });

  it("normalizes lowercase methods", () => {
    expect(normalizeProxyRequest(valid({ method: "get", body: null }), DEFAULT_LIMITS).method).toBe("GET");
  });

  it("rejects unsupported methods", () => {
    expectCode(() => normalizeProxyRequest(valid({ method: "TRACE" }), DEFAULT_LIMITS), "UNSUPPORTED_METHOD");
    expectCode(() => normalizeProxyRequest(valid({ method: "CONNECT" }), DEFAULT_LIMITS), "UNSUPPORTED_METHOD");
  });

  it("rejects schema violations", () => {
    expectCode(() => normalizeProxyRequest(null, DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(() => normalizeProxyRequest([], DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(() => normalizeProxyRequest(valid({ extra: true }), DEFAULT_LIMITS), "INVALID_REQUEST");
    const missingOptions = valid();
    delete missingOptions.options;
    expectCode(() => normalizeProxyRequest(missingOptions, DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(
      () => normalizeProxyRequest(valid({ options: { timeoutMs: 20000, followRedirects: true, maxRedirects: 5, maxResponseBytes: 4194304, extra: 1 } }), DEFAULT_LIMITS),
      "INVALID_REQUEST",
    );
    expectCode(
      () => normalizeProxyRequest(valid({ options: { timeoutMs: 999, followRedirects: true, maxRedirects: 5, maxResponseBytes: 100 } }), DEFAULT_LIMITS),
      "INVALID_REQUEST",
    );
    expectCode(
      () => normalizeProxyRequest(valid({ headers: { "x-num": 5 } }), DEFAULT_LIMITS),
      "INVALID_REQUEST",
    );
    expectCode(
      () => normalizeProxyRequest(valid({ body: { encoding: "utf8", data: "x" } }), DEFAULT_LIMITS),
      "INVALID_REQUEST",
    );
  });

  it("rejects invalid base64 and GET/HEAD bodies", () => {
    expectCode(() => normalizeProxyRequest(valid({ body: { encoding: "base64", data: "@@@@" } }), DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(() => normalizeProxyRequest(valid({ body: { encoding: "base64", data: "abc" } }), DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(() => normalizeProxyRequest(valid({ method: "GET", body: { encoding: "base64", data: Buffer.from("x").toString("base64") } }), DEFAULT_LIMITS), "INVALID_REQUEST");
    expectCode(() => normalizeProxyRequest(valid({ method: "HEAD", body: { encoding: "base64", data: Buffer.from("x").toString("base64") } }), DEFAULT_LIMITS), "INVALID_REQUEST");
  });

  it("enforces request body limits", () => {
    const big = Buffer.alloc(20, 1).toString("base64");
    expectCode(
      () => normalizeProxyRequest(valid({ body: { encoding: "base64", data: big } }), { ...DEFAULT_LIMITS, maxRequestBytes: 10 }),
      "REQUEST_TOO_LARGE",
    );
  });

  it("clamps options to gateway limits", () => {
    const req = normalizeProxyRequest(
      valid({ options: { timeoutMs: 24000, followRedirects: false, maxRedirects: 5, maxResponseBytes: 1000 } }),
      { maxRequestBytes: 1000, maxResponseBytes: 500, maxRedirects: 2, targetTimeoutMs: 3000 },
    );
    expect(req.options).toEqual({ timeoutMs: 3000, followRedirects: false, maxRedirects: 2, maxResponseBytes: 500 });
  });
});
