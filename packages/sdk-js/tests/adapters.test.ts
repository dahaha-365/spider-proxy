import assert from "node:assert/strict";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test } from "./harness.ts";
import {
  createBunAdapter,
  createFetchAdapter,
  createGatewayTransport,
  createUndiciAdapter,
  selectDefaultAdapter,
} from "../src/index.ts";

function fakeFetchReturning(options: {
  status?: number;
  headers?: unknown;
  body?: Uint8Array;
  calls?: Array<{ url: string; init: any }>;
}) {
  return async (url: any, init: any) => {
    options.calls?.push({ url: String(url), init });
    const body = options.body ?? new Uint8Array([104, 105]);
    return {
      status: options.status ?? 200,
      headers: options.headers ?? {},
      arrayBuffer: async () => {
        const copy = new Uint8Array(body);
        return copy.buffer;
      },
    };
  };
}

test("adapters: fetch adapter converts response status, headers (multi set-cookie) and bytes", async () => {
  const calls: Array<{ url: string; init: any }> = [];
  const headers = new Headers();
  headers.append("content-type", "text/plain");
  headers.append("set-cookie", "a=1; Path=/");
  headers.append("set-cookie", "b=2; HttpOnly");
  headers.append("x-custom", "yes");
  const fetchImpl = fakeFetchReturning({
    status: 202,
    headers,
    body: new Uint8Array([1, 2, 3, 255]),
    calls,
  });
  const adapter = createFetchAdapter(fetchImpl);
  assert.equal(adapter.name, "fetch");
  const requestBody = new TextEncoder().encode("payload");
  const response = await adapter.send({
    url: "https://gateway.test/v1/proxy",
    method: "POST",
    headers: { "Content-Type": "application/json", "X-SP-Version": "1" },
    body: requestBody,
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]!.url, "https://gateway.test/v1/proxy");
  assert.equal(calls[0]!.init.method, "POST");
  assert.equal(calls[0]!.init.headers["X-SP-Version"], "1");
  assert.deepEqual(calls[0]!.init.body, requestBody);
  assert.equal(response.statusCode, 202);
  assert.deepEqual(Array.from(response.body), [1, 2, 3, 255]);
  assert.deepEqual(response.headers["content-type"], ["text/plain"]);
  assert.deepEqual(response.headers["set-cookie"], ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.deepEqual(response.headers["x-custom"], ["yes"]);
});

test("adapters: bun adapter converts response through fetch", async () => {
  const calls: Array<{ url: string; init: any }> = [];
  const adapter = createBunAdapter(
    fakeFetchReturning({
      status: 204,
      headers: { "x-bun": "1" },
      body: new Uint8Array(0),
      calls,
    }),
  );
  assert.equal(adapter.name, "bun");
  const response = await adapter.send({
    url: "https://gateway.test/v1/proxy",
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: new Uint8Array([123, 125]),
  });
  assert.equal(calls.length, 1);
  assert.equal(response.statusCode, 204);
  assert.equal(response.headers["x-bun"]![0], "1");
  assert.equal(response.body.byteLength, 0);
});

test("adapters: undici adapter converts a real local HTTP response", async () => {
  const server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (chunk) => chunks.push(Buffer.from(chunk)));
    req.on("end", () => {
      res.writeHead(201, {
        "content-type": "application/octet-stream",
        "x-test": "yes",
        "set-cookie": ["c1=1", "c2=2"],
      });
      res.end(Buffer.from([0, 1, 2, 255]));
    });
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  try {
    const port = (server.address() as AddressInfo).port;
    const adapter = createUndiciAdapter();
    assert.equal(adapter.name, "undici");
    const response = await adapter.send({
      url: "http://127.0.0.1:" + String(port) + "/v1/proxy",
      method: "POST",
      headers: { "content-type": "application/json" },
      body: new TextEncoder().encode('{"a":1}'),
      timeoutMs: 5000,
    });
    assert.equal(response.statusCode, 201);
    assert.deepEqual(Array.from(response.body), [0, 1, 2, 255]);
    assert.deepEqual(response.headers["content-type"], ["application/octet-stream"]);
    assert.deepEqual(response.headers["x-test"], ["yes"]);
    const cookies = response.headers["set-cookie"] ?? [];
    assert.equal(cookies.length, 2);
    assert.ok(cookies.includes("c1=1"));
    assert.ok(cookies.includes("c2=2"));
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});

test("adapters: GatewayTransport delegates to adapter and selectDefaultAdapter uses injected fetch", async () => {
  const fetchImpl = fakeFetchReturning({ status: 200, headers: { "x-a": "b" }, body: new Uint8Array([7]) });
  const transport = createGatewayTransport({ adapter: createFetchAdapter(fetchImpl) });
  const result = await transport.send({
    nodeId: "n",
    endpoint: "https://gateway.test",
    url: "https://gateway.test/v1/proxy",
    method: "POST",
    headers: { "X-SP-Version": "1" },
    body: new Uint8Array([1]),
    timeoutMs: 1000,
  });
  assert.equal(result.statusCode, 200);
  assert.deepEqual(Array.from(result.body as Uint8Array), [7]);
  assert.deepEqual(result.headers["x-a"], ["b"]);

  const defaultAdapter = selectDefaultAdapter(fetchImpl);
  assert.equal(defaultAdapter.name, "fetch");
  const response = await defaultAdapter.send({
    url: "https://gateway.test/v1/proxy",
    method: "POST",
    headers: {},
    body: new Uint8Array([1]),
  });
  assert.equal(response.statusCode, 200);
});
