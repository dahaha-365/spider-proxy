import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { ProxyEngine } from "../../src/core/proxy-engine";
import { createPinnedLookup, createPinnedAgent } from "../../src/security/pinned-connection";
import { UndiciTransport } from "../../src/transport/undici-client";
import { FakeResolver, testClassifier, testConfig, textResponse } from "../helpers";
import type { NormalizedProxyRequest } from "../../src/core/request-normalizer";

const addresses = [
  { address: "93.184.216.34", family: 4 as const },
  { address: "2606:4700:4700::1111", family: 6 as const },
];

describe("pinned DNS lookup", () => {
  it("returns only the pre-validated addresses", () => {
    const lookup = createPinnedLookup(addresses);
    let result: unknown;
    lookup("evil-rebind.test", {}, (err, address, family) => {
      expect(err).toBeNull();
      result = { address, family };
    });
    expect(result).toEqual({ address: "93.184.216.34", family: 4 });

    let all: unknown;
    lookup("evil-rebind.test", { all: true }, (err, list) => {
      expect(err).toBeNull();
      all = list;
    });
    expect(all).toEqual([
      { address: "93.184.216.34", family: 4 },
      { address: "2606:4700:4700::1111", family: 6 },
    ]);

    let v6: unknown;
    lookup("evil-rebind.test", { family: 6 }, (err, address, family) => {
      expect(err).toBeNull();
      v6 = { address, family };
    });
    expect(v6).toEqual({ address: "2606:4700:4700::1111", family: 6 });
  });

  it("fails with ENOTFOUND when no pinned address matches the requested family", () => {
    const lookup = createPinnedLookup([{ address: "93.184.216.34", family: 4 }]);
    let code: string | undefined;
    lookup("x.test", { family: 6 }, (err) => {
      code = (err as NodeJS.ErrnoException | null)?.code;
    });
    expect(code).toBe("ENOTFOUND");
  });

  it("supports the (hostname, callback) signature", () => {
    const lookup = createPinnedLookup([{ address: "93.184.216.34", family: 4 }]) as unknown as (
      host: string,
      cb: (err: NodeJS.ErrnoException | null, address: string, family: number) => void,
    ) => void;
    let address: string | undefined;
    lookup("anything.test", (err, addr) => {
      expect(err).toBeNull();
      address = addr;
    });
    expect(address).toBe("93.184.216.34");
  });
});

describe("pinned connection integration", () => {
  let port = 0;
  const server = createServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ host: req.headers.host, url: req.url, method: req.method }));
  });

  beforeAll(async () => {
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    port = (server.address() as AddressInfo).port;
  });

  afterAll(async () => {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  it("connects to the validated IP while keeping the original Host header", async () => {
    const resolver = new FakeResolver({ "pinned.test": [{ address: "127.0.0.1", family: 4 }] });
    const config = testConfig({ allowedPorts: [port] });
    const engine = new ProxyEngine({
      config,
      resolver,
      classifier: testClassifier,
      transport: new UndiciTransport(),
    });
    const request: NormalizedProxyRequest = {
      url: `http://pinned.test:${port}/hello?x=1`,
      method: "GET",
      headers: { "user-agent": "pinned-test" },
      body: null,
      options: { timeoutMs: 5000, followRedirects: true, maxRedirects: 2, maxResponseBytes: 1024 },
    };
    const result = await engine.execute(request);
    expect(result.statusCode).toBe(200);
    const body = JSON.parse(result.body.toString()) as { host: string; url: string; method: string };
    expect(body).toEqual({ host: `pinned.test:${port}`, url: "/hello?x=1", method: "GET" });
    expect(resolver.calls).toEqual(["pinned.test"]);
  });

  it("uses the pinned agent without contacting system DNS", async () => {
    const agent = createPinnedAgent([{ address: "127.0.0.1", family: 4 }]);
    try {
      const { request } = await import("undici");
      const res = await request(`http://nonexistent.invalid:${port}/agent-test`, { dispatcher: agent });
      expect(res.statusCode).toBe(200);
      const text = await res.body.text();
      expect(JSON.parse(text).host).toBe(`nonexistent.invalid:${port}`);
    } finally {
      await agent.close();
    }
  });
});
