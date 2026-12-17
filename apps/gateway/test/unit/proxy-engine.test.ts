import { describe, expect, it } from "vitest";
import { GatewayError } from "../../src/core/error-mapper";
import { ProxyEngine } from "../../src/core/proxy-engine";
import type { NormalizedProxyRequest } from "../../src/core/request-normalizer";
import { DnsResolutionError } from "../../src/security/dns-resolver";
import { FakeResolver, FakeTransport, testClassifier, testConfig, textResponse } from "../helpers";

function baseRequest(overrides: Partial<NormalizedProxyRequest> = {}): NormalizedProxyRequest {
  return {
    url: "http://target.test/resource",
    method: "GET",
    headers: { "user-agent": "bot", connection: "close", "x-sp-signature": "secret", host: "evil" },
    body: null,
    options: { timeoutMs: 5000, followRedirects: true, maxRedirects: 3, maxResponseBytes: 1024 },
    ...overrides,
  };
}

async function expectCode(promise: Promise<unknown>, code: string): Promise<void> {
  try {
    await promise;
  } catch (err) {
    expect(err).toBeInstanceOf(GatewayError);
    expect((err as GatewayError).code).toBe(code);
    return;
  }
  throw new Error(`expected ${code}`);
}

describe("ProxyEngine", () => {
  it("validates URLs, resolves DNS and sends filtered headers to the pinned transport", async () => {
    const resolver = new FakeResolver();
    const transport = new FakeTransport(() => textResponse(200, "hello"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    const result = await engine.execute(baseRequest());
    expect(result.statusCode).toBe(200);
    expect(result.body.toString()).toBe("hello");
    expect(resolver.calls).toEqual(["target.test"]);
    expect(transport.calls).toHaveLength(1);
    const sent = transport.calls[0]!;
    expect(sent.addresses).toEqual([{ address: "127.0.0.1", family: 4 }]);
    expect(sent.headers).toEqual({ "user-agent": "bot" });
    expect(sent.url.href).toBe("http://target.test/resource");
  });

  it("rejects invalid URLs and blocked schemes before touching DNS", async () => {
    const resolver = new FakeResolver();
    const transport = new FakeTransport(() => textResponse(200, "x"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    await expectCode(engine.execute(baseRequest({ url: "ftp://target.test/x" })), "INVALID_URL");
    await expectCode(engine.execute(baseRequest({ url: "http://localhost/x" })), "SSRF_BLOCKED");
    expect(resolver.calls).toEqual([]);
    expect(transport.calls).toEqual([]);
  });

  it("blocks DNS answers pointing to private addresses", async () => {
    const resolver = new FakeResolver({ "private.test": [{ address: "10.1.2.3", family: 4 }] });
    const transport = new FakeTransport(() => textResponse(200, "x"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    await expectCode(engine.execute(baseRequest({ url: "http://private.test/" })), "SSRF_BLOCKED");
    expect(transport.calls).toEqual([]);
  });

  it("blocks mixed public/private DNS answers", async () => {
    const resolver = new FakeResolver({
      "mixed.test": [
        { address: "93.184.216.34", family: 4 },
        { address: "127.0.0.1", family: 4 },
      ],
    });
    const transport = new FakeTransport(() => textResponse(200, "x"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport });
    await expectCode(engine.execute(baseRequest({ url: "http://mixed.test/" })), "SSRF_BLOCKED");
    expect(transport.calls).toEqual([]);
  });

  it("maps DNS failures to TARGET_DNS_FAILED", async () => {
    const resolver = new FakeResolver({ "nx.test": new DnsResolutionError("ENOTFOUND") });
    const transport = new FakeTransport(() => textResponse(200, "x"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    await expectCode(engine.execute(baseRequest({ url: "http://nx.test/" })), "TARGET_DNS_FAILED");
  });

  it("follows redirects with re-validation and re-resolution", async () => {
    const resolver = new FakeResolver();
    const transport = new FakeTransport((req) => {
      if (req.url.pathname === "/resource") {
        return textResponse(302, "", { location: "/next" });
      }
      return textResponse(200, "final");
    });
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    const result = await engine.execute(baseRequest());
    expect(result.body.toString()).toBe("final");
    expect(transport.calls.map((c) => c.url.pathname)).toEqual(["/resource", "/next"]);
    expect(resolver.calls.length).toBe(2);
  });

  it("blocks redirects to private hosts and metadata addresses", async () => {
    const resolver = new FakeResolver({ "private.test": [{ address: "10.0.0.5", family: 4 }] });
    const transport = new FakeTransport((req) => {
      if (req.url.pathname === "/to-private") {
        return textResponse(302, "", { location: "http://private.test/secret" });
      }
      if (req.url.pathname === "/to-meta") {
        return textResponse(302, "", { location: "http://169.254.169.254/latest/meta-data/" });
      }
      return textResponse(302, "", { location: "/to-private" });
    });
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    await expectCode(engine.execute(baseRequest({ url: "http://target.test/to-meta" })), "TARGET_REDIRECT_BLOCKED");
    await expectCode(engine.execute(baseRequest({ url: "http://target.test/to-private" })), "TARGET_REDIRECT_BLOCKED");
    await expectCode(engine.execute(baseRequest({ url: "http://target.test/loop" })), "TARGET_REDIRECT_BLOCKED");
  });

  it("returns 3xx responses as-is when followRedirects is false", async () => {
    const resolver = new FakeResolver();
    const transport = new FakeTransport(() => textResponse(302, "", { location: "https://example.com/" }));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    const result = await engine.execute(
      baseRequest({ options: { timeoutMs: 5000, followRedirects: false, maxRedirects: 3, maxResponseBytes: 1024 } }),
    );
    expect(result.statusCode).toBe(302);
    expect(transport.calls).toHaveLength(1);
  });

  it("propagates target responses including 4xx/5xx", async () => {
    const resolver = new FakeResolver();
    const transport = new FakeTransport(() => textResponse(503, "unavailable"));
    const engine = new ProxyEngine({ config: testConfig(), resolver, transport, classifier: testClassifier });
    const result = await engine.execute(baseRequest());
    expect(result.statusCode).toBe(503);
    expect(result.body.toString()).toBe("unavailable");
  });
});
