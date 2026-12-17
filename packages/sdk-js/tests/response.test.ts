import assert from "node:assert/strict";
import { test } from "./harness.ts";
import { ResponseHeaders, SpiderProxyResponse } from "../src/index.ts";

test("response: headers are case-insensitive and preserve multiple set-cookie values", () => {
  const headers = new ResponseHeaders({
    "Content-Type": "text/plain; charset=utf-8",
    "Set-Cookie": ["a=1; Path=/", "b=2; HttpOnly"],
    "X-SP-Request-Id": "req_123",
  });
  assert.equal(headers.get("content-type"), "text/plain; charset=utf-8");
  assert.equal(headers.get("CONTENT-TYPE"), "text/plain; charset=utf-8");
  assert.equal(headers.has("x-sp-request-id"), true);
  assert.deepEqual(headers.getSetCookie(), ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.deepEqual(headers.getAll("set-cookie"), ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.deepEqual(headers.rawHeaders["set-cookie"], ["a=1; Path=/", "b=2; HttpOnly"]);
  assert.equal(headers.get("set-cookie"), "a=1; Path=/, b=2; HttpOnly");
  assert.equal(headers.get("missing"), null);
});

test("response: wrapper exposes target status, bytes, text, json, url and gateway metadata", () => {
  const jsonBody = new TextEncoder().encode(JSON.stringify({ ok: true, items: [1, 2] }));
  const jsonResponse = new SpiderProxyResponse({
    status: 201,
    headers: {
      "content-type": ["application/json"],
      "x-sp-request-id": ["req_abc"],
      "x-sp-gateway-version": ["1.0.0"],
    },
    body: jsonBody,
    url: "https://example.com/api",
    nodeId: "node-a",
    elapsedMs: 42,
  });
  assert.equal(jsonResponse.status, 201);
  assert.equal(jsonResponse.statusCode, 201);
  assert.equal(jsonResponse.ok, true);
  assert.equal(jsonResponse.text(), JSON.stringify({ ok: true, items: [1, 2] }));
  assert.deepEqual(jsonResponse.json(), { ok: true, items: [1, 2] });
  assert.deepEqual(jsonResponse.bytes(), jsonBody);
  assert.equal(jsonResponse.arrayBuffer().byteLength, jsonBody.byteLength);
  assert.equal(jsonResponse.url, "https://example.com/api");
  assert.equal(jsonResponse.requestId, "req_abc");
  assert.equal(jsonResponse.gatewayVersion, "1.0.0");
  assert.equal(jsonResponse.nodeId, "node-a");
  assert.equal(jsonResponse.elapsedMs, 42);
  assert.equal(jsonResponse.headers.get("Content-Type"), "application/json");
  assert.equal(jsonResponse.header("x-sp-request-id"), "req_abc");

  const binaryBody = new Uint8Array([0, 1, 2, 254, 255]);
  const binaryResponse = new SpiderProxyResponse({
    status: 404,
    headers: { "content-type": "application/octet-stream" },
    body: binaryBody,
  });
  assert.equal(binaryResponse.status, 404);
  assert.equal(binaryResponse.ok, false);
  assert.deepEqual(binaryResponse.bytes(), binaryBody);
  assert.equal(binaryResponse.getSetCookie().length, 0);
  assert.equal(binaryResponse.requestId, null);
  assert.equal(binaryResponse.gatewayVersion, null);
});
