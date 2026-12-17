import { describe, expect, it } from "vitest";
import { GatewayError } from "../../src/core/error-mapper";
import { StaticKeyProvider } from "../../src/auth/key-provider";
import { buildLegacyProxyRequest, isLegacyRequest } from "../../src/protocols/legacy-adapter";
import { routeProxyRequest } from "../../src/protocols/protocol-router";
import { testConfig } from "../helpers";

const config = testConfig();
const keyProvider = new StaticKeyProvider({});

function expectCode(fn: () => unknown, code: string): void {
  try {
    fn();
  } catch (err) {
    expect(err).toBeInstanceOf(GatewayError);
    expect((err as GatewayError).code).toBe(code);
    return;
  }
  throw new Error(`expected ${code}`);
}

describe("legacy Proxytourl adapter", () => {
  it("detects legacy requests case-insensitively", () => {
    expect(isLegacyRequest({ Proxytourl: "https://example.com" })).toBe(true);
    expect(isLegacyRequest({ proxytourl: "https://example.com" })).toBe(true);
    expect(isLegacyRequest({ "x-other": "1" })).toBe(false);
  });

  it("translates the legacy request into the normalized model", () => {
    const req = buildLegacyProxyRequest({
      headers: {
        Proxytourl: "https://example.com/data?a=1",
        Host: "gateway.example",
        Referer: "https://ref.example",
        Origin: "https://origin.example",
        "X-Forwarded-For": "1.2.3.4",
        "X-Real-IP": "1.2.3.4",
        Via: "1.1 gw",
        "X-Amzn-Trace-Id": "Root=1",
        "CF-Connecting-IP": "1.2.3.4",
        "X-Appengine-Country": "US",
        "User-Agent": "legacy-crawler/1.0",
        Accept: "*/*",
      },
      method: "GET",
      rawBody: Buffer.alloc(0),
      config,
    });
    expect(req).toEqual({
      url: "https://example.com/data?a=1",
      method: "GET",
      headers: { "user-agent": "legacy-crawler/1.0", accept: "*/*" },
      body: null,
      options: {
        timeoutMs: config.targetTimeoutMs,
        followRedirects: true,
        maxRedirects: config.maxRedirects,
        maxResponseBytes: config.maxResponseBytes,
      },
    });
  });

  it("keeps the request body bytes for POST", () => {
    const req = buildLegacyProxyRequest({
      headers: { Proxytourl: "https://example.com/post" },
      method: "post",
      rawBody: Buffer.from("k=v"),
      config,
    });
    expect(req.method).toBe("POST");
    expect(req.body?.toString()).toBe("k=v");
  });

  it("rejects missing URL, unsupported method, GET body and oversized body", () => {
    expectCode(
      () => buildLegacyProxyRequest({ headers: { Proxytourl: "   " }, method: "GET", rawBody: Buffer.alloc(0), config }),
      "INVALID_REQUEST",
    );
    expectCode(
      () => buildLegacyProxyRequest({ headers: { Proxytourl: "https://example.com" }, method: "TRACE", rawBody: Buffer.alloc(0), config }),
      "UNSUPPORTED_METHOD",
    );
    expectCode(
      () =>
        buildLegacyProxyRequest({
          headers: { Proxytourl: "https://example.com" },
          method: "GET",
          rawBody: Buffer.from("x"),
          config,
        }),
      "INVALID_REQUEST",
    );
    expectCode(
      () =>
        buildLegacyProxyRequest({
          headers: { Proxytourl: "https://example.com" },
          method: "POST",
          rawBody: Buffer.alloc(11),
          config: { ...config, maxRequestBytes: 10 },
        }),
      "REQUEST_TOO_LARGE",
    );
  });

  it("returns LEGACY_DISABLED through the router when legacy is turned off", () => {
    expectCode(
      () =>
        routeProxyRequest({
          method: "GET",
          path: "/v1/proxy",
          headers: { proxytourl: "https://example.com" },
          rawBody: Buffer.alloc(0),
          nowSeconds: 1700000000,
          config: { ...config, legacyEnabled: false },
          keyProvider,
        }),
      "LEGACY_DISABLED",
    );
  });
});
