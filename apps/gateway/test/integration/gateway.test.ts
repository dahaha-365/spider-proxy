import { createServer, type IncomingMessage, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { buildAuthHeaders } from "../../src/auth/hmac";
import type { GatewayConfig } from "../../src/config/env";
import { createHandler } from "../../src/handler";
import { silentLogger } from "../../src/observability/logger";
import type { ProxyEngineOptions } from "../../src/core/proxy-engine";
import { FakeResolver, makeEvent, parseBody, testClassifier, testConfig, type HttpEventInput } from "../helpers";
import type { HttpApiEvent } from "../../src/handler";

const FIXED_NOW_MS = 1_700_000_000_000;
const NOW_SECONDS = FIXED_NOW_MS / 1000;

interface RecordedRequest {
  method: string;
  url: string;
  headers: Record<string, string | string[] | undefined>;
  body: Buffer;
}

interface TestServer {
  port: number;
  server: Server;
  requests: RecordedRequest[];
  close(): Promise<void>;
}

async function startServer(
  handler: (req: IncomingMessage, body: Buffer, res: import("node:http").ServerResponse) => void,
): Promise<TestServer> {
  const requests: RecordedRequest[] = [];
  const server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (c: Buffer) => chunks.push(c));
    req.on("end", () => {
      const body = Buffer.concat(chunks);
      requests.push({ method: req.method ?? "", url: req.url ?? "", headers: req.headers, body });
      handler(req, body, res);
    });
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const port = (server.address() as AddressInfo).port;
  return {
    port,
    server,
    requests,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

let serverA: TestServer;
let serverB: TestServer;
let resolver: FakeResolver;

function targetUrl(path: string): string {
  return `http://target.test:${serverA.port}${path}`;
}

function makeHandler(overrides: Partial<GatewayConfig> = {}, extra: Partial<ProxyEngineOptions> = {}) {
  const config = testConfig({ allowedPorts: [80, 443, serverA.port, serverB.port], ...overrides });
  return createHandler({
    config,
    resolver,
    classifier: testClassifier,
    clock: () => FIXED_NOW_MS,
    logger: silentLogger,
    ...extra,
  });
}

function payload(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    url: targetUrl("/echo"),
    method: "GET",
    headers: { "user-agent": "MyCrawler/1.0", "x-custom": "yes" },
    body: null,
    options: { timeoutMs: 20000, followRedirects: true, maxRedirects: 5, maxResponseBytes: 4_194_304 },
    ...overrides,
  };
}

function signedEvent(
  bodyPayload: Record<string, unknown>,
  options: {
    keyId?: string;
    secret?: string;
    timestamp?: number;
    nonce?: string;
    signHeaders?: boolean;
    eventBodyAsBase64?: boolean;
    extraHeaders?: Record<string, string>;
  } = {},
): HttpApiEvent {
  const raw = JSON.stringify(bodyPayload);
  const nonce = options.nonce ?? "0123456789abcdef0123456789abcdef";
  const timestamp = options.timestamp ?? NOW_SECONDS;
  const headers: Record<string, string> = {
    "content-type": "application/json",
    ...(options.extraHeaders ?? {}),
  };
  if (options.signHeaders !== false) {
    const auth = buildAuthHeaders({
      keyId: options.keyId ?? "test-key",
      secret: options.secret ?? "test-secret",
      method: "POST",
      path: "/v1/proxy",
      timestamp,
      nonce,
      body: raw,
    });
    for (const [k, v] of Object.entries(auth)) headers[k.toLowerCase()] = v;
  }
  if (options.eventBodyAsBase64) {
    return makeEvent({ headers, body: Buffer.from(raw, "utf8").toString("base64"), isBase64Encoded: true });
  }
  return makeEvent({ headers, body: raw });
}

function errorCodeOf(res: { headers: Record<string, string> }): string | undefined {
  return res.headers["X-SP-Error-Code"];
}

beforeAll(async () => {
  const binaryBytes = Buffer.from([0, 1, 2, 3, 250, 251, 252, 253, 254, 255]);
  serverB = await startServer((_req, _body, res) => {
    res.writeHead(200, { "content-type": "text/plain" });
    res.end("server-b");
  });

  let loopCount = 0;
  let slowCounter = 0;
  serverA = await startServer((req, body, res) => {
    const url = new URL(req.url ?? "/", "http://target.test");
    switch (url.pathname) {
      case "/echo": {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(
          JSON.stringify({
            method: req.method,
            url: req.url,
            headers: req.headers,
            bodyBase64: body.toString("base64"),
          }),
        );
        return;
      }
      case "/text":
        res.writeHead(201, { "content-type": "text/plain; charset=utf-8" });
        res.end("created");
        return;
      case "/binary":
        res.writeHead(200, {
          "content-type": "application/octet-stream",
          "x-binary-len": String(binaryBytes.length),
        });
        res.end(binaryBytes);
        return;
      case "/cookies":
        res.writeHead(200, {
          "content-type": "text/plain",
          "set-cookie": ["a=1; Path=/", "b=2; HttpOnly"],
        });
        res.end("cookies");
        return;
      case "/redirect":
        res.writeHead(302, { location: "/text" });
        res.end();
        return;
      case "/redirect-other":
        res.writeHead(302, { location: `http://other.test:${serverB.port}/b` });
        res.end();
        return;
      case "/redirect-meta":
        res.writeHead(302, { location: "http://169.254.169.254/latest/meta-data/" });
        res.end();
        return;
      case "/redirect-private":
        res.writeHead(302, { location: `http://private.test:${serverA.port}/secret` });
        res.end();
        return;
      case "/loop":
        loopCount += 1;
        res.writeHead(302, { location: "/loop" });
        res.end();
        return;
      case "/notfound":
        res.writeHead(404, { "content-type": "text/plain" });
        res.end("missing");
        return;
      case "/big":
        res.writeHead(200, { "content-type": "text/plain" });
        res.end("x".repeat(5000));
        return;
      case "/slow":
        slowCounter += 1;
        setTimeout(() => {
          if (!res.destroyed) {
            res.writeHead(200, { "content-type": "text/plain" });
            res.end("late");
          }
        }, 400);
        return;
      default:
        res.writeHead(500, { "content-type": "text/plain" });
        res.end("unexpected " + url.pathname);
    }
  });

  resolver = new FakeResolver({
    "target.test": [{ address: "127.0.0.1", family: 4 }],
    "other.test": [{ address: "127.0.0.1", family: 4 }],
    "private.test": [{ address: "10.0.0.5", family: 4 }],
  });

  void binaryBytes;
  void loopCount;
  void slowCounter;
});

afterAll(async () => {
  await serverA.close();
  await serverB.close();
});

describe("gateway Lambda handler integration", () => {
  it("serves /health and /v1/capabilities without auth", async () => {
    const handler = makeHandler();
    const health = await handler(makeEvent({ method: "GET", path: "/health" }));
    expect(health.statusCode).toBe(200);
    expect(JSON.parse(health.body)).toEqual({ status: "ok", version: "1.0.0" });

    const caps = await handler(makeEvent({ method: "GET", path: "/v1/capabilities" }));
    expect(caps.statusCode).toBe(200);
    expect(JSON.parse(caps.body)).toEqual({
      protocolVersion: "1",
      maxRequestBytes: 4_194_304,
      maxResponseBytes: 4_194_304,
      supportedMethods: ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"],
      legacyEnabled: true,
    });
  });

  it("proxies a signed GET request and strips proxy headers from the target request", async () => {
    const handler = makeHandler();
    const before = serverA.requests.length;
    const res = await handler(signedEvent(payload()));
    expect(res.statusCode).toBe(200);
    expect(res.headers["X-SP-Request-Id"]).toMatch(/^req_[0-9a-f]+$/);
    expect(res.headers["X-SP-Gateway-Version"]).toBe("1.0.0");
    expect(res.headers["X-SP-Error-Code"]).toBeUndefined();

    const echo = JSON.parse(res.body) as { method: string; headers: Record<string, string>; bodyBase64: string };
    expect(echo.method).toBe("GET");
    expect(echo.headers["user-agent"]).toBe("MyCrawler/1.0");
    expect(echo.headers["x-custom"]).toBe("yes");
    for (const key of Object.keys(echo.headers)) {
      expect(key.startsWith("x-sp-"), key).toBe(false);
    }
    expect(echo.headers["proxytourl"]).toBeUndefined();
    expect(echo.bodyBase64).toBe("");
    expect(serverA.requests.length).toBe(before + 1);
  });

  it("forwards binary POST bodies and returns binary responses base64-encoded", async () => {
    const handler = makeHandler();
    const bodyBytes = Buffer.from([0, 1, 2, 3, 250, 251, 252, 253, 254, 255]);
    const res = await handler(
      signedEvent(
        payload({
          url: targetUrl("/echo"),
          method: "POST",
          headers: { "content-type": "application/octet-stream" },
          body: { encoding: "base64", data: bodyBytes.toString("base64") },
        }),
      ),
    );
    expect(res.statusCode).toBe(200);
    const echo = JSON.parse(res.body) as { method: string; bodyBase64: string };
    expect(echo.method).toBe("POST");
    expect(Buffer.from(echo.bodyBase64, "base64").equals(bodyBytes)).toBe(true);

    const bin = await handler(signedEvent(payload({ url: targetUrl("/binary") })));
    expect(bin.statusCode).toBe(200);
    expect(bin.isBase64Encoded).toBe(true);
    expect(parseBody(bin).equals(bodyBytes)).toBe(true);
    expect(bin.headers["x-binary-len"]).toBe(String(bodyBytes.length));
  });

  it("passes through target status codes and text bodies without wrapping", async () => {
    const handler = makeHandler();
    const created = await handler(signedEvent(payload({ url: targetUrl("/text") })));
    expect(created.statusCode).toBe(201);
    expect(created.isBase64Encoded).toBe(false);
    expect(created.body).toBe("created");
    expect(created.headers["content-type"]).toBe("text/plain; charset=utf-8");

    const missing = await handler(signedEvent(payload({ url: targetUrl("/notfound") })));
    expect(missing.statusCode).toBe(404);
    expect(missing.body).toBe("missing");
    expect(missing.headers["X-SP-Error-Code"]).toBeUndefined();
  });

  it("preserves multiple Set-Cookie values in the cookies array", async () => {
    const handler = makeHandler();
    const res = await handler(signedEvent(payload({ url: targetUrl("/cookies") })));
    expect(res.statusCode).toBe(200);
    expect(res.cookies).toEqual(["a=1; Path=/", "b=2; HttpOnly"]);
    expect(res.headers["set-cookie"]).toBeUndefined();
  });

  it("follows same-origin and cross-origin redirects", async () => {
    const handler = makeHandler();
    const same = await handler(signedEvent(payload({ url: targetUrl("/redirect") })));
    expect(same.statusCode).toBe(201);
    expect(same.body).toBe("created");

    const cross = await handler(signedEvent(payload({ url: targetUrl("/redirect-other") })));
    expect(cross.statusCode).toBe(200);
    expect(cross.body).toBe("server-b");
  });

  it("blocks redirects to metadata, private DNS answers and redirect loops", async () => {
    const handler = makeHandler();
    const meta = await handler(signedEvent(payload({ url: targetUrl("/redirect-meta") })));
    expect(meta.statusCode).toBe(502);
    expect(errorCodeOf(meta)).toBe("TARGET_REDIRECT_BLOCKED");

    const priv = await handler(signedEvent(payload({ url: targetUrl("/redirect-private") })));
    expect(priv.statusCode).toBe(502);
    expect(errorCodeOf(priv)).toBe("TARGET_REDIRECT_BLOCKED");

    const limited = makeHandler({ maxRedirects: 2 });
    const loop = await limited(signedEvent(payload({ url: targetUrl("/loop") })));
    expect(loop.statusCode).toBe(502);
    expect(errorCodeOf(loop)).toBe("TARGET_REDIRECT_BLOCKED");
  });

  it("supports legacy Proxytourl requests until disabled", async () => {
    const handler = makeHandler();
    const legacy = await handler(
      makeEvent({
        method: "GET",
        path: "/v1/proxy",
        headers: {
          Proxytourl: targetUrl("/echo"),
          "user-agent": "old-scrapy-client",
          "x-forwarded-for": "1.2.3.4",
          Referer: "https://ref.example/",
        },
      }),
    );
    expect(legacy.statusCode).toBe(200);
    const echo = JSON.parse(legacy.body) as { method: string; headers: Record<string, string> };
    expect(echo.method).toBe("GET");
    expect(echo.headers["user-agent"]).toBe("old-scrapy-client");
    expect(echo.headers["proxytourl"]).toBeUndefined();
    expect(echo.headers["x-forwarded-for"]).toBeUndefined();
    expect(echo.headers["referer"]).toBeUndefined();

    const disabled = makeHandler({ legacyEnabled: false });
    const res = await disabled(
      makeEvent({
        method: "GET",
        path: "/v1/proxy",
        headers: { Proxytourl: targetUrl("/echo") },
      }),
    );
    expect(res.statusCode).toBe(410);
    expect(errorCodeOf(res)).toBe("LEGACY_DISABLED");
  });

  it("rejects bad auth before any target request is made", async () => {
    const handler = makeHandler();
    const before = serverA.requests.filter((r) => r.url === "/echo").length;

    const unsigned = await handler(
      makeEvent({ headers: { "content-type": "application/json" }, body: JSON.stringify(payload()) }),
    );
    expect(unsigned.statusCode).toBe(401);
    expect(errorCodeOf(unsigned)).toBe("AUTH_FAILED");

    const badSig = await handler(signedEvent(payload(), { secret: "wrong-secret", keyId: "test-key" }));
    expect(badSig.statusCode).toBe(401);
    expect(errorCodeOf(badSig)).toBe("AUTH_FAILED");

    const expired = await handler(signedEvent(payload(), { timestamp: NOW_SECONDS - 61 }));
    expect(expired.statusCode).toBe(401);
    expect(errorCodeOf(expired)).toBe("AUTH_TIMESTAMP_EXPIRED");

    const after = serverA.requests.filter((r) => r.url === "/echo").length;
    expect(after).toBe(before);

    const envelope = JSON.parse(unsigned.body) as { error: { code: string; message: string; requestId: string; retryable: boolean } };
    expect(envelope.error.code).toBe("AUTH_FAILED");
    expect(envelope.error.retryable).toBe(false);
    expect(envelope.error.requestId).toBe(unsigned.headers["X-SP-Request-Id"]);
  });

  it("validates request schema, methods, URLs and body size", async () => {
    const handler = makeHandler();

    const invalid = await handler(signedEvent({ url: targetUrl("/echo") }));
    expect(invalid.statusCode).toBe(400);
    expect(errorCodeOf(invalid)).toBe("INVALID_REQUEST");

    const method = await handler(signedEvent(payload({ method: "TRACE" })));
    expect(method.statusCode).toBe(405);
    expect(errorCodeOf(method)).toBe("UNSUPPORTED_METHOD");

    const ssrf = await handler(signedEvent(payload({ url: "http://127.0.0.1/" })));
    expect(ssrf.statusCode).toBe(403);
    expect(errorCodeOf(ssrf)).toBe("SSRF_BLOCKED");

    const privateDns = await handler(signedEvent(payload({ url: `http://private.test:${serverA.port}/` })));
    expect(privateDns.statusCode).toBe(403);
    expect(errorCodeOf(privateDns)).toBe("SSRF_BLOCKED");

    const badUrl = await handler(signedEvent(payload({ url: "ftp://example.com/" })));
    expect(badUrl.statusCode).toBe(400);
    expect(errorCodeOf(badUrl)).toBe("INVALID_URL");

    const getBody = await handler(
      signedEvent(payload({ body: { encoding: "base64", data: Buffer.from("x").toString("base64") } })),
    );
    expect(getBody.statusCode).toBe(400);
    expect(errorCodeOf(getBody)).toBe("INVALID_REQUEST");

    const small = makeHandler({ maxRequestBytes: 10 });
    const tooLarge = await small(
      signedEvent(payload({ method: "POST", body: { encoding: "base64", data: Buffer.alloc(20, 65).toString("base64") } })),
    );
    expect(tooLarge.statusCode).toBe(413);
    expect(errorCodeOf(tooLarge)).toBe("REQUEST_TOO_LARGE");

    const notFoundRoute = await handler(makeEvent({ method: "POST", path: "/other", body: "{}" }));
    expect(notFoundRoute.statusCode).toBe(400);
    expect(errorCodeOf(notFoundRoute)).toBe("INVALID_REQUEST");

    const wrongMethod = await handler(makeEvent({ method: "GET", path: "/v1/proxy" }));
    expect(wrongMethod.statusCode).toBe(405);
    expect(errorCodeOf(wrongMethod)).toBe("UNSUPPORTED_METHOD");
  });

  it("accepts base64-encoded Lambda event bodies", async () => {
    const handler = makeHandler();
    const res = await handler(signedEvent(payload({ url: targetUrl("/text") }), { eventBodyAsBase64: true }));
    expect(res.statusCode).toBe(201);
    expect(res.body).toBe("created");
  });

  it("enforces target timeout, response size and DNS error mapping", async () => {
    const handler = makeHandler();
    const slow = makeHandler({ targetTimeoutMs: 150 });
    const timeout = await slow(signedEvent(payload({ url: targetUrl("/slow") })));
    expect(timeout.statusCode).toBe(504);
    expect(errorCodeOf(timeout)).toBe("TARGET_TIMEOUT");
    expect(JSON.parse(timeout.body).error.retryable).toBe(true);

    const small = makeHandler({ maxResponseBytes: 100 });
    const tooLarge = await small(signedEvent(payload({ url: targetUrl("/big") })));
    expect(tooLarge.statusCode).toBe(502);
    expect(errorCodeOf(tooLarge)).toBe("RESPONSE_TOO_LARGE");
    expect(JSON.parse(tooLarge.body).error.retryable).toBe(false);

    const dns = await handler(signedEvent(payload({ url: "http://doesnotexist.test/" })));
    expect(dns.statusCode).toBe(502);
    expect(errorCodeOf(dns)).toBe("TARGET_DNS_FAILED");

    // wait for the slow server timer to settle before closing servers
    await new Promise((r) => setTimeout(r, 450));
  });
});
