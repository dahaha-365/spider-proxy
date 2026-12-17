import assert from "node:assert/strict";
import { readJson, repoFile, test } from "./harness.ts";
import {
  AuthenticationError,
  ConfigError,
  ERROR_TABLE,
  GatewayError,
  InvalidRequestError,
  NoHealthyNodesError,
  PayloadTooLargeError,
  RateLimitedError,
  SecurityError,
  SpiderProxy,
  SpiderProxyError,
  UpstreamError,
  canonicalRequest,
  computeContentSha256,
  verifySignature,
  type Transport,
  type TransportRequest,
  type TransportResponse,
} from "../src/index.ts";

const FIXED_CLOCK = 1700000000000;
const ENCODER = new TextEncoder();
const DECODER = new TextDecoder();

type Responder = (req: TransportRequest, call: number) => TransportResponse | Promise<TransportResponse>;

class FakeTransport implements Transport {
  requests: TransportRequest[] = [];
  closed = false;
  responder: Responder;

  constructor(responder: Responder) {
    this.responder = responder;
  }

  send(req: TransportRequest): Promise<TransportResponse> {
    this.requests.push(req);
    return Promise.resolve(this.responder(req, this.requests.length - 1));
  }

  close(): void {
    this.closed = true;
  }
}

function always(response: TransportResponse): Responder {
  return () => response;
}

function sequence(...responses: TransportResponse[]): Responder {
  let index = 0;
  return () => {
    if (index >= responses.length) {
      throw new Error("FakeTransport script exhausted after " + String(index) + " calls");
    }
    const response = responses[index]!;
    index += 1;
    return response;
  };
}

function target(
  status: number,
  body: string | Uint8Array = "ok",
  extraHeaders: Record<string, string | string[]> = {},
): TransportResponse {
  const headers: Record<string, string | string[]> = {
    "content-type": ["text/plain; charset=utf-8"],
    "x-sp-request-id": ["req_test"],
    "x-sp-gateway-version": ["1.0.0"],
    ...extraHeaders,
  };
  return {
    statusCode: status,
    headers,
    body: typeof body === "string" ? ENCODER.encode(body) : body,
  };
}

function gatewayError(
  code: string,
  status?: number,
  message = "boom",
  requestId = "req_err",
): TransportResponse {
  const info = ERROR_TABLE[code];
  const httpStatus = status ?? info?.httpStatus ?? 500;
  return {
    statusCode: httpStatus,
    headers: {
      "content-type": ["application/json"],
      "x-sp-error-code": [code],
      "x-sp-request-id": [requestId],
      "x-sp-gateway-version": ["1.0.0"],
    },
    body: ENCODER.encode(
      JSON.stringify({
        error: {
          code,
          message,
          requestId,
          retryable: info?.retryable ?? false,
        },
      }),
    ),
  };
}

function parsePayload(req: TransportRequest): any {
  return JSON.parse(DECODER.decode(req.body));
}

function verifySignedRequest(
  req: TransportRequest,
  secret: string,
  keyId: string,
  expectedTimestamp?: string,
): void {
  const headers = req.headers;
  assert.equal(headers["X-SP-Version"], "1");
  assert.equal(headers["X-SP-Key-Id"], keyId);
  assert.match(headers["X-SP-Timestamp"]!, /^\d+$/);
  if (expectedTimestamp !== undefined) {
    assert.equal(headers["X-SP-Timestamp"], expectedTimestamp);
  }
  assert.match(headers["X-SP-Nonce"]!, /^[0-9a-f]{32}$/);
  assert.equal(headers["X-SP-Content-SHA256"], computeContentSha256(req.body));
  const canonical = canonicalRequest({
    method: "POST",
    path: "/v1/proxy",
    timestamp: headers["X-SP-Timestamp"]!,
    nonce: headers["X-SP-Nonce"]!,
    contentSha256: headers["X-SP-Content-SHA256"]!,
  });
  assert.equal(verifySignature(secret, canonical, headers["X-SP-Signature"]!), true);
}

function makeClient(transport: Transport, options: any = {}): SpiderProxy {
  const { retry, nodes, ...rest } = options;
  return new SpiderProxy({
    nodes: nodes ?? [{ id: "a", endpoint: "https://gw-a.test/", region: "us-east-1" }],
    secret: "test-secret",
    keyId: "personal-01",
    transport,
    clock: () => FIXED_CLOCK,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 3, ...(retry ?? {}) },
    ...rest,
  });
}

function twoNodes(): any[] {
  return [
    { id: "a", endpoint: "https://gw-a.test", region: "us-east-1" },
    { id: "b", endpoint: "https://gw-b.test", region: "us-west-2" },
  ];
}

test("client: signs request, serializes ProxyRequest JSON and wraps target response", async () => {
  const transport = new FakeTransport(
    always(target(200, "hello world", { "content-type": ["text/plain"] })),
  );
  const client = makeClient(transport);
  const response = await client.get("https://example.com/path?x=1", {
    headers: { "X-Custom": "Value", Cookie: "a=1" },
  });
  assert.equal(transport.requests.length, 1);
  const req = transport.requests[0]!;
  assert.equal(req.nodeId, "a");
  assert.equal(req.endpoint, "https://gw-a.test");
  assert.equal(req.url, "https://gw-a.test/v1/proxy");
  assert.equal(req.method, "POST");
  assert.equal(req.headers["Content-Type"], "application/json");
  verifySignedRequest(req, "test-secret", "personal-01", "1700000000");

  const payload = parsePayload(req);
  assert.deepEqual(Object.keys(payload).sort(), ["body", "headers", "method", "options", "url"]);
  assert.equal(payload.url, "https://example.com/path?x=1");
  assert.equal(payload.method, "GET");
  assert.deepEqual(payload.headers, { "x-custom": "Value", cookie: "a=1" });
  assert.equal(payload.body, null);
  assert.deepEqual(Object.keys(payload.options).sort(), [
    "followRedirects",
    "maxRedirects",
    "maxResponseBytes",
    "timeoutMs",
  ]);
  assert.equal(payload.options.timeoutMs, 24000);
  assert.equal(payload.options.followRedirects, true);
  assert.equal(payload.options.maxRedirects, 5);
  assert.equal(payload.options.maxResponseBytes, 4194304);

  assert.equal(response.status, 200);
  assert.equal(response.statusCode, 200);
  assert.equal(response.ok, true);
  assert.equal(response.text(), "hello world");
  assert.equal(response.headers.get("Content-Type"), "text/plain");
  assert.equal(response.requestId, "req_test");
  assert.equal(response.gatewayVersion, "1.0.0");
  assert.equal(response.nodeId, "a");
  assert.equal(response.url, "https://example.com/path?x=1");
  assert.equal(response.elapsedMs, 0);
  assert.deepEqual(client.stats(), {
    requests: 1,
    successes: 1,
    failures: 0,
    retries: 0,
    attempts: 1,
    gatewayErrors: 0,
    targetErrors: 0,
  });
});

test("client: clamps options and supports query parameters", async () => {
  const transport = new FakeTransport(always(target(200)));
  const client = makeClient(transport);
  await client.get("https://example.com/search", {
    timeoutMs: 500,
    followRedirects: false,
    maxRedirects: 99,
    maxResponseBytes: 99999999,
    query: { q: "a b", n: 2, flag: true },
  });
  let payload = parsePayload(transport.requests[0]!);
  assert.equal(payload.url, "https://example.com/search?q=a+b&n=2&flag=true");
  assert.equal(payload.options.timeoutMs, 1000);
  assert.equal(payload.options.followRedirects, false);
  assert.equal(payload.options.maxRedirects, 5);
  assert.equal(payload.options.maxResponseBytes, 4194304);

  await client.get("https://example.com/other", { maxRedirects: -1, maxResponseBytes: 0 });
  payload = parsePayload(transport.requests[1]!);
  assert.equal(payload.options.maxRedirects, 0);
  assert.equal(payload.options.maxResponseBytes, 1);
});

test("client: serializes json, string and binary request bodies to standard base64", async () => {
  const transport = new FakeTransport(always(target(200)));
  const client = makeClient(transport);

  await client.post("https://example.com/api", { hello: "世界" });
  let payload = parsePayload(transport.requests[0]!);
  assert.equal(payload.method, "POST");
  assert.deepEqual(payload.body, {
    encoding: "base64",
    data: Buffer.from(JSON.stringify({ hello: "世界" }), "utf8").toString("base64"),
  });

  await client.post("https://example.com/api", "text-body");
  payload = parsePayload(transport.requests[1]!);
  assert.equal(Buffer.from(payload.body.data, "base64").toString("utf8"), "text-body");

  await client.post("https://example.com/api", new Uint8Array([0, 1, 2, 255]));
  payload = parsePayload(transport.requests[2]!);
  assert.equal(payload.body.data, "AAEC/w==");

  await client.post("https://example.com/api");
  payload = parsePayload(transport.requests[3]!);
  assert.equal(payload.body, null);

  await client.request("PUT", "https://example.com/api", { json: { a: 1 } });
  payload = parsePayload(transport.requests[4]!);
  assert.equal(payload.method, "PUT");
  assert.equal(Buffer.from(payload.body.data, "base64").toString("utf8"), '{"a":1}');

  const buffer = new Uint8Array([65, 66, 67]).buffer;
  await client.request("PATCH", "https://example.com/api", { body: buffer });
  payload = parsePayload(transport.requests[5]!);
  assert.equal(Buffer.from(payload.body.data, "base64").toString("utf8"), "ABC");
});

test("client: handles binary, base64-encoded and json target responses", async () => {
  const binaryTransport = new FakeTransport(
    always(
      target(200, new Uint8Array([9, 8, 7]), {
        "content-type": ["application/octet-stream"],
      }),
    ),
  );
  const binaryClient = makeClient(binaryTransport);
  const binaryResponse = await binaryClient.get("https://example.com/file");
  assert.deepEqual(Array.from(binaryResponse.bytes()), [9, 8, 7]);
  assert.equal(binaryResponse.arrayBuffer().byteLength, 3);
  assert.equal(binaryResponse.headers.get("content-type"), "application/octet-stream");

  const base64Bytes = ENCODER.encode(Buffer.from([4, 5, 6]).toString("base64"));
  const base64Transport = new FakeTransport(
    always({
      statusCode: 200,
      headers: { "content-type": ["application/octet-stream"] },
      body: base64Bytes,
      decoded: false,
    }),
  );
  const base64Response = await makeClient(base64Transport).get("https://example.com/file");
  assert.deepEqual(Array.from(base64Response.bytes()), [4, 5, 6]);

  const base64StringTransport = new FakeTransport(
    always({
      statusCode: 200,
      headers: { "content-type": ["application/octet-stream"] },
      body: Buffer.from([1, 2, 3]).toString("base64"),
      isBase64Encoded: true,
    }),
  );
  const base64StringResponse = await makeClient(base64StringTransport).get("https://example.com/file");
  assert.deepEqual(Array.from(base64StringResponse.bytes()), [1, 2, 3]);

  const jsonTransport = new FakeTransport(
    always(
      target(200, JSON.stringify({ items: [1, 2], ok: true }), {
        "content-type": ["application/json"],
      }),
    ),
  );
  const jsonResponse = await makeClient(jsonTransport).get("https://example.com/api");
  assert.deepEqual(jsonResponse.json(), { items: [1, 2], ok: true });
});

test("client: preserves multiple set-cookie target headers", async () => {
  const transport = new FakeTransport(
    always({
      statusCode: 200,
      headers: {
        "content-type": ["text/plain"],
        "set-cookie": ["a=1; Path=/", "b=2; HttpOnly"],
      },
      body: ENCODER.encode("ok"),
    }),
  );
  const response = await makeClient(transport).get("https://example.com");
  assert.deepEqual(response.getSetCookie(), ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.deepEqual(response.headers.getSetCookie(), ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.equal(response.headers.get("Set-Cookie"), "a=1; Path=/, b=2; HttpOnly");
  assert.deepEqual(response.headers.rawHeaders["set-cookie"], ["a=1; Path=/", "b=2; HttpOnly"]);
});

test("client: maps every errors.json code to its exception class and updates health per rules", async () => {
  const entries = readJson("packages/protocol/test-vectors/errors.json").errors as Array<{
    code: string;
    httpStatus: number;
    retryable: boolean;
    exception: string;
  }>;
  const classes: Record<string, new (...args: any[]) => SpiderProxyError> = {
    SpiderProxyError,
    AuthenticationError,
    InvalidRequestError,
    SecurityError,
    PayloadTooLargeError,
    UpstreamError,
    RateLimitedError,
    GatewayError,
  };
  const nonHealth = new Set([
    "AUTH_FAILED",
    "AUTH_TIMESTAMP_EXPIRED",
    "INVALID_REQUEST",
    "INVALID_URL",
    "SSRF_BLOCKED",
    "UNSUPPORTED_METHOD",
    "REQUEST_TOO_LARGE",
    "RESPONSE_TOO_LARGE",
    "TARGET_REDIRECT_BLOCKED",
    "LEGACY_DISABLED",
  ]);
  for (const entry of entries) {
    const transport = new FakeTransport(always(gatewayError(entry.code, entry.httpStatus)));
    const client = makeClient(transport);
    await assert.rejects(
      client.get("https://example.com", { maxRetries: 0 }),
      (err: any) => {
        const ErrorClass = classes[entry.exception]!;
        assert.ok(err instanceof ErrorClass, entry.code + " should be " + entry.exception);
        assert.ok(err instanceof SpiderProxyError);
        assert.equal(err.code, entry.code);
        assert.equal(err.requestId, "req_err");
        assert.equal(err.retryable, entry.retryable);
        assert.equal(err.statusCode, entry.httpStatus);
        assert.equal(err.nodeId, "a");
        return true;
      },
    );
    assert.equal(transport.requests.length, 1, entry.code + " attempts");
    const health = client.health()[0]!;
    if (nonHealth.has(entry.code)) {
      assert.equal(health.requests, 0, entry.code + " must not affect health");
      assert.equal(health.failures, 0);
    } else {
      assert.equal(health.requests, 1, entry.code + " should record failure");
      assert.equal(health.failures, 1);
    }
  }
});

test("client: network transport failures map to GatewayError and record failure", async () => {
  const transport = new FakeTransport(() => {
    throw new Error("connect ECONNREFUSED");
  });
  const client = makeClient(transport);
  await assert.rejects(
    client.get("https://example.com", { maxRetries: 0 }),
    (err: any) => {
      assert.ok(err instanceof GatewayError);
      assert.equal(err.code, "GATEWAY_INTERNAL_ERROR");
      assert.equal(err.retryable, true);
      assert.equal(err.statusCode, 500);
      assert.equal(err.nodeId, "a");
      return true;
    },
  );
  assert.equal(transport.requests.length, 1);
  const health = client.health()[0]!;
  assert.equal(health.requests, 1);
  assert.equal(health.failures, 1);
});

test("client: GET retries retryable gateway error on a different node", async () => {
  const transport = new FakeTransport(
    sequence(gatewayError("TARGET_CONNECT_FAILED"), target(200, "ok")),
  );
  const client = makeClient(transport, { nodes: twoNodes() });
  const response = await client.get("https://example.com", { maxRetries: 2 });
  assert.equal(response.text(), "ok");
  assert.equal(transport.requests.length, 2);
  assert.equal(transport.requests[0]!.nodeId, "a");
  assert.equal(transport.requests[1]!.nodeId, "b");
  verifySignedRequest(transport.requests[0]!, "test-secret", "personal-01");
  verifySignedRequest(transport.requests[1]!, "test-secret", "personal-01");
  const health = client.health();
  const a = health.find((h) => h.nodeId === "a")!;
  const b = health.find((h) => h.nodeId === "b")!;
  assert.equal(a.requests, 1);
  assert.equal(a.failures, 1);
  assert.equal(b.requests, 1);
  assert.equal(b.successes, 1);
  assert.equal(b.state, "healthy");
  assert.equal(client.stats().retries, 1);
  assert.equal(client.stats().attempts, 2);
});

test("client: POST does not retry unless idempotent", async () => {
  const transport1 = new FakeTransport(always(gatewayError("TARGET_CONNECT_FAILED")));
  const client1 = makeClient(transport1, { nodes: twoNodes() });
  await assert.rejects(
    client1.post("https://example.com", "data", { maxRetries: 3 }),
    (err: any) => err instanceof UpstreamError && err.code === "TARGET_CONNECT_FAILED",
  );
  assert.equal(transport1.requests.length, 1);

  const transport2 = new FakeTransport(
    sequence(gatewayError("TARGET_CONNECT_FAILED"), target(200, "ok")),
  );
  const client2 = makeClient(transport2, { nodes: twoNodes() });
  const response = await client2.post("https://example.com", "data", {
    maxRetries: 3,
    idempotent: true,
  });
  assert.equal(response.text(), "ok");
  assert.equal(transport2.requests.length, 2);
  assert.equal(transport2.requests[1]!.nodeId, "b");
});

test("client: retries retryable target status for GET but not POST", async () => {
  const transport1 = new FakeTransport(sequence(target(503, "busy"), target(200, "ok")));
  const client1 = makeClient(transport1, { nodes: twoNodes() });
  const response = await client1.get("https://example.com", { maxRetries: 2 });
  assert.equal(response.status, 200);
  assert.equal(response.text(), "ok");
  assert.equal(transport1.requests.length, 2);
  const a = client1.health().find((h) => h.nodeId === "a")!;
  assert.equal(a.failures, 1);
  assert.equal(a.state, "healthy");

  const transport2 = new FakeTransport(sequence(target(503, "busy"), target(200, "ok")));
  const client2 = makeClient(transport2, { nodes: twoNodes() });
  const postResponse = await client2.post("https://example.com", "data", { maxRetries: 2 });
  assert.equal(postResponse.status, 503);
  assert.equal(postResponse.text(), "busy");
  assert.equal(transport2.requests.length, 1);
  assert.equal(client2.health()[0]!.failures, 1);

  const transport3 = new FakeTransport(always(target(404, "missing")));
  const client3 = makeClient(transport3);
  const notFound = await client3.get("https://example.com", { maxRetries: 2 });
  assert.equal(notFound.status, 404);
  assert.equal(transport3.requests.length, 1);
  const h3 = client3.health()[0]!;
  assert.equal(h3.requests, 1);
  assert.equal(h3.successes, 1);
  assert.equal(h3.failures, 0);
});

test("client: non-retryable errors are not retried and do not change health", async () => {
  for (const code of [
    "AUTH_FAILED",
    "AUTH_TIMESTAMP_EXPIRED",
    "INVALID_REQUEST",
    "INVALID_URL",
    "SSRF_BLOCKED",
    "UNSUPPORTED_METHOD",
    "REQUEST_TOO_LARGE",
    "RESPONSE_TOO_LARGE",
    "TARGET_REDIRECT_BLOCKED",
    "LEGACY_DISABLED",
    "TARGET_TLS_FAILED",
  ]) {
    const transport = new FakeTransport(always(gatewayError(code)));
    const client = makeClient(transport, { nodes: twoNodes() });
    await assert.rejects(
      client.get("https://example.com", { maxRetries: 3 }),
      (err: any) => err.code === code,
    );
    assert.equal(transport.requests.length, 1, code + " attempts");
    const healthEntries = client.health();
    const totalRequests = healthEntries.reduce((sum, h) => sum + h.requests, 0);
    if (code === "TARGET_TLS_FAILED") {
      assert.equal(totalRequests, 1, code + " records failure");
      const failed = healthEntries.find((h) => h.requests === 1)!;
      assert.equal(failed.failures, 1);
    } else {
      assert.equal(totalRequests, 0, code + " must not change health");
    }
  }
});

test("client: total deadline bounds attempts and payload timeoutMs clamps from remaining", async () => {
  const clockA = { now: 1000 };
  const transportA = new FakeTransport(() => {
    clockA.now += 600;
    return gatewayError("TARGET_CONNECT_FAILED");
  });
  const clientA = new SpiderProxy({
    nodes: [{ id: "a", endpoint: "https://gw.test" }],
    secret: "s",
    keyId: "k",
    transport: transportA,
    clock: () => clockA.now,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 10 },
  });
  await assert.rejects(
    clientA.get("https://example.com", { timeoutMs: 1000, maxRetries: 5 }),
    (err: any) => err.code === "TARGET_CONNECT_FAILED",
  );
  assert.equal(transportA.requests.length, 2);

  const clockB = { now: 1000 };
  const transportB = new FakeTransport(() => {
    clockB.now += 1200;
    return gatewayError("TARGET_CONNECT_FAILED");
  });
  const clientB = new SpiderProxy({
    nodes: [{ id: "a", endpoint: "https://gw.test" }],
    secret: "s",
    keyId: "k",
    transport: transportB,
    clock: () => clockB.now,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 10 },
  });
  await assert.rejects(
    clientB.get("https://example.com", { timeoutMs: 1000, maxRetries: 5 }),
    (err: any) => err.code === "TARGET_CONNECT_FAILED",
  );
  assert.equal(transportB.requests.length, 1);

  const clockC = { now: 1000 };
  const transportC = new FakeTransport((_req, call) => {
    if (call === 0) {
      clockC.now += 4500;
      return gatewayError("TARGET_CONNECT_FAILED");
    }
    return target(200, "ok");
  });
  const clientC = new SpiderProxy({
    nodes: [{ id: "a", endpoint: "https://gw.test" }],
    secret: "s",
    keyId: "k",
    transport: transportC,
    clock: () => clockC.now,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 5 },
  });
  const responseC = await clientC.get("https://example.com", { timeoutMs: 5000, maxRetries: 3 });
  assert.equal(responseC.text(), "ok");
  assert.equal(transportC.requests.length, 2);
  assert.equal(parsePayload(transportC.requests[0]!).options.timeoutMs, 5000);
  assert.equal(parsePayload(transportC.requests[1]!).options.timeoutMs, 1000);
});

test("client: maxAttempts caps total attempts", async () => {
  const transport = new FakeTransport(always(gatewayError("TARGET_CONNECT_FAILED")));
  const client = makeClient(transport, {
    nodes: twoNodes(),
    retry: { maxAttempts: 2, jitter: false, backoffBaseMs: 0, backoffMaxMs: 0 },
  });
  await assert.rejects(
    client.get("https://example.com", { maxRetries: 5, timeoutMs: 20000 }),
    (err: any) => err.code === "TARGET_CONNECT_FAILED",
  );
  assert.equal(transport.requests.length, 2);
});

test("client: retries reuse the same node when no alternative is eligible", async () => {
  const transport = new FakeTransport(
    sequence(gatewayError("TARGET_CONNECT_FAILED"), target(200, "ok")),
  );
  const client = makeClient(transport);
  const response = await client.get("https://example.com", { maxRetries: 2 });
  assert.equal(response.text(), "ok");
  assert.equal(transport.requests.length, 2);
  assert.equal(transport.requests[0]!.nodeId, "a");
  assert.equal(transport.requests[1]!.nodeId, "a");
});

test("client: NoHealthyNodesError without bypass and circuit breaker recovery", async () => {
  const emptyTransport = new FakeTransport(always(target(200)));
  const emptyClient = makeClient(emptyTransport, { nodes: [] });
  await assert.rejects(
    emptyClient.get("https://example.com"),
    (err: any) => err instanceof NoHealthyNodesError,
  );
  assert.equal(emptyTransport.requests.length, 0);

  const disabledTransport = new FakeTransport(always(target(200)));
  const disabledClient = makeClient(disabledTransport, {
    nodes: [{ id: "a", endpoint: "https://gw.test", enabled: false }],
  });
  await assert.rejects(
    disabledClient.get("https://example.com"),
    (err: any) => err instanceof NoHealthyNodesError,
  );
  assert.equal(disabledTransport.requests.length, 0);

  const clock = { now: 1000 };
  const transport = new FakeTransport(always(gatewayError("TARGET_CONNECT_FAILED")));
  const client = new SpiderProxy({
    nodes: [{ id: "a", endpoint: "https://gw.test" }],
    secret: "s",
    keyId: "k",
    transport,
    clock: () => clock.now,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 3 },
  });
  for (let i = 0; i < 3; i += 1) {
    await assert.rejects(
      client.get("https://example.com", { maxRetries: 0 }),
      (err: any) => err instanceof UpstreamError,
    );
  }
  assert.equal(transport.requests.length, 3);
  let health = client.health()[0]!;
  assert.equal(health.state, "open");
  assert.equal(health.cooldownUntil, 31000);
  assert.equal(health.requests, 3);
  assert.equal(health.failures, 3);

  await assert.rejects(
    client.get("https://example.com", { maxRetries: 0 }),
    (err: any) => err instanceof NoHealthyNodesError,
  );
  assert.equal(transport.requests.length, 3);

  clock.now = 31000;
  transport.responder = always(target(200, "recovered"));
  const recovered = await client.get("https://example.com", { maxRetries: 0 });
  assert.equal(recovered.text(), "recovered");
  health = client.health()[0]!;
  assert.equal(health.state, "healthy");
  assert.equal(health.cooldownUntil, null);
  assert.equal(health.successes, 1);
  assert.equal(health.requests, 4);
});

test("client: domain policies, preferredRegions, region and request overrides", async () => {
  const transport = new FakeTransport(always(target(200, "ok")));
  const client = makeClient(transport, {
    nodes: twoNodes(),
    strategy: "round_robin",
    policies: {
      version: 1,
      defaults: { timeoutMs: 15000 },
      policies: [
        {
          domain: "example.com",
          match: "suffix",
          timeoutMs: 12000,
          preferredRegions: ["us-west-2"],
        },
        {
          domain: "api.example.org",
          match: "exact",
          timeoutMs: 9000,
          preferredRegions: ["us-east-1"],
        },
      ],
    },
  });

  await client.get("https://sub.example.com/data");
  let req = transport.requests[0]!;
  let payload = parsePayload(req);
  assert.equal(req.nodeId, "b");
  assert.equal(payload.options.timeoutMs, 12000);

  await client.get("https://api.example.org/data");
  req = transport.requests[1]!;
  payload = parsePayload(req);
  assert.equal(req.nodeId, "a");
  assert.equal(payload.options.timeoutMs, 9000);

  await client.get("https://notexample.com/data");
  req = transport.requests[2]!;
  payload = parsePayload(req);
  assert.equal(payload.options.timeoutMs, 15000);
  assert.equal(req.nodeId, "a");

  await client.get("https://api.example.org/data", { timeoutMs: 5000, region: "us-west-2" });
  req = transport.requests[3]!;
  payload = parsePayload(req);
  assert.equal(req.nodeId, "b");
  assert.equal(payload.options.timeoutMs, 5000);

  const countBefore = transport.requests.length;
  await assert.rejects(
    client.get("https://example.com/data", { region: "eu-central-1" }),
    (err: any) => err instanceof NoHealthyNodesError,
  );
  assert.equal(transport.requests.length, countBefore);

  await assert.rejects(
    client.request("TRACE", "https://example.com/data"),
    (err: any) => err instanceof InvalidRequestError && err.code === "UNSUPPORTED_METHOD",
  );
  await assert.rejects(
    client.get("not a url"),
    (err: any) => err instanceof InvalidRequestError && err.code === "INVALID_URL",
  );
  assert.equal(transport.requests.length, countBefore);
});

test("client: session affinity pins and remaps after node failure", async () => {
  const nodes = [
    { id: "a", endpoint: "https://gw-a.test" },
    { id: "b", endpoint: "https://gw-b.test" },
    { id: "c", endpoint: "https://gw-c.test" },
  ];
  const policies = {
    version: 1,
    policies: [{ domain: "example.com", match: "suffix" as const, affinity: true }],
  };
  const transport = new FakeTransport(always(target(200, "ok")));
  const client = makeClient(transport, { nodes, strategy: "round_robin", policies });
  const picked: string[] = [];
  for (let i = 0; i < 3; i += 1) {
    const response = await client.get("https://example.com/page", { sessionKey: "sess-1" });
    picked.push(response.nodeId!);
  }
  assert.deepEqual(picked, ["a", "a", "a"]);

  const clock = { now: 1000 };
  const transport2 = new FakeTransport((req) => {
    if (req.nodeId === "a") return gatewayError("TARGET_CONNECT_FAILED");
    return target(200, "ok");
  });
  const client2 = new SpiderProxy({
    nodes,
    secret: "test-secret",
    keyId: "k",
    transport: transport2,
    clock: () => clock.now,
    strategy: "round_robin",
    policies,
    retry: { jitter: false, backoffBaseMs: 0, backoffMaxMs: 0, maxAttempts: 3 },
  });
  for (let i = 0; i < 3; i += 1) {
    await assert.rejects(
      client2.get("https://example.com/page", { sessionKey: "sess-1", maxRetries: 0 }),
      (err: any) => err instanceof UpstreamError,
    );
  }
  assert.deepEqual(
    transport2.requests.map((r) => r.nodeId),
    ["a", "a", "a"],
  );
  const remapped = await client2.get("https://example.com/page", {
    sessionKey: "sess-1",
    maxRetries: 0,
  });
  assert.equal(remapped.nodeId, "c");
  assert.equal(remapped.text(), "ok");
  assert.deepEqual(
    transport2.requests.map((r) => r.nodeId),
    ["a", "a", "a", "c"],
  );
});

test("client: fromFile/fromConfigFile load fixture config and use auth secretEnv", async () => {
  const expected = readJson("tests/fixtures/config/expected.json");
  const fixturePath = repoFile("tests/fixtures/config/spider-proxy.yaml");

  const transport = new FakeTransport(always(target(200, "ok")));
  const client = await SpiderProxy.fromFile(fixturePath, {
    transport,
    env: { SP_TEST_SECRET: "fixture-secret" },
    clock: () => FIXED_CLOCK,
  });
  assert.deepEqual(client.nodes(), expected.nodes);
  const response = await client.get("https://api.example.org/data");
  assert.equal(response.text(), "ok");
  const req = transport.requests[0]!;
  assert.equal(req.nodeId, "test-a");
  const payload = parsePayload(req);
  assert.equal(payload.options.timeoutMs, 9000);
  assert.equal(payload.options.followRedirects, true);
  verifySignedRequest(req, "fixture-secret", "test-key", "1700000000");

  const transport2 = new FakeTransport(always(target(200, "ok")));
  const client2 = await SpiderProxy.fromConfigFile(fixturePath, {
    transport: transport2,
    env: { SP_TEST_SECRET: "fixture-secret" },
    clock: () => FIXED_CLOCK,
  });
  assert.deepEqual(client2.nodes(), expected.nodes);

  const transport3 = new FakeTransport(always(target(200, "ok")));
  const client3 = new SpiderProxy({
    configFile: fixturePath,
    transport: transport3,
    env: { SP_TEST_SECRET: "fixture-secret" },
    clock: () => FIXED_CLOCK,
  });
  assert.deepEqual(client3.nodes(), expected.nodes);
  await client3.get("https://api.example.org/data");
  verifySignedRequest(transport3.requests[0]!, "fixture-secret", "test-key");

  const missingSecretClient = await SpiderProxy.fromFile(fixturePath, {
    transport: new FakeTransport(always(target(200))),
    env: {},
  });
  await assert.rejects(
    missingSecretClient.get("https://api.example.org/data"),
    (err: any) => err instanceof ConfigError,
  );
});

test("client: custom logger, metrics, close and strict=false never bypass the proxy", async () => {
  const logCalls: Array<{ level: string; message: string; meta?: Record<string, unknown> }> = [];
  const logger = {
    debug(message: string, meta?: Record<string, unknown>) {
      logCalls.push({ level: "debug", message, meta });
    },
    info(message: string, meta?: Record<string, unknown>) {
      logCalls.push({ level: "info", message, meta });
    },
    warn(message: string, meta?: Record<string, unknown>) {
      logCalls.push({ level: "warn", message, meta });
    },
    error(message: string, meta?: Record<string, unknown>) {
      logCalls.push({ level: "error", message, meta });
    },
  };
  const metricEvents: any[] = [];
  const metrics = {
    record(event: any) {
      metricEvents.push(event);
    },
  };
  let directFetchCalled = false;
  const directFetchSpy = async () => {
    directFetchCalled = true;
    throw new Error("must not bypass the proxy");
  };
  const transport = new FakeTransport(always(target(200, "proxied")));
  const client = makeClient(transport, {
    secret: "top-secret",
    strict: false,
    logger,
    metrics,
    fetch: directFetchSpy,
  });
  const response = await client.get("https://example.com", {
    headers: { Cookie: "session=COOKIE_SECRET", Authorization: "Bearer TOKEN_SECRET" },
  });
  assert.equal(response.text(), "proxied");
  assert.equal(directFetchCalled, false);
  assert.equal(transport.requests.length, 1);
  assert.equal(transport.requests[0]!.url, "https://gw-a.test/v1/proxy");
  assert.ok(logCalls.length > 0);
  const logDump = JSON.stringify(logCalls);
  assert.equal(logDump.includes("top-secret"), false);
  assert.equal(logDump.includes("COOKIE_SECRET"), false);
  assert.equal(logDump.includes("TOKEN_SECRET"), false);
  assert.ok(metricEvents.some((e) => e.type === "attempt"));
  assert.ok(metricEvents.some((e) => e.type === "request" && e.outcome === "success"));

  await client.close();
  assert.equal(transport.closed, true);
  await client.close();
  await assert.rejects(
    client.get("https://example.com"),
    (err: any) => err instanceof SpiderProxyError && err.code === "CLIENT_CLOSED",
  );

  const seenUrls: string[] = [];
  const fakeFetch = async (url: any, init: any) => {
    seenUrls.push(String(url));
    return {
      status: 200,
      headers: new Headers({
        "content-type": "text/plain",
        "x-sp-request-id": "req_fetch",
        "x-sp-gateway-version": "1.0.0",
      }),
      arrayBuffer: async () => ENCODER.encode("proxied-fetch").buffer,
    };
  };
  const fetchClient = new SpiderProxy({
    nodes: [{ id: "n", endpoint: "https://gw-fetch.test/" }],
    secret: "test-secret",
    keyId: "k",
    fetch: fakeFetch,
    strict: false,
    clock: () => FIXED_CLOCK,
  });
  const fetchResponse = await fetchClient.get("https://target.example/secret");
  assert.equal(fetchResponse.text(), "proxied-fetch");
  assert.deepEqual(seenUrls, ["https://gw-fetch.test/v1/proxy"]);
});
