import assert from "node:assert/strict";
import {
  ResponseHeaders,
  SpiderProxyResponse,
  errorFromEnvelope,
  RateLimitedError,
} from "../../../packages/sdk-js/src/index.ts";

const headers = new ResponseHeaders({
  "Content-Type": "text/plain; charset=utf-8",
  "Set-Cookie": ["a=1; Path=/", "b=2; HttpOnly"],
  "X-SP-Request-Id": "req_contract",
  "X-SP-Gateway-Version": "1.0.0",
});
assert.equal(headers.get("content-type"), "text/plain; charset=utf-8");
assert.equal(headers.get("CONTENT-TYPE"), "text/plain; charset=utf-8");
assert.deepEqual(headers.getSetCookie(), ["a=1; Path=/", "b=2; HttpOnly"]);
assert.deepEqual(headers.rawHeaders["set-cookie"], ["a=1; Path=/", "b=2; HttpOnly"]);

const body = new TextEncoder().encode(JSON.stringify({ hello: "world" }));
const response = new SpiderProxyResponse({
  status: 201,
  headers,
  body,
  url: "https://example.com/api",
  nodeId: "node-1",
  elapsedMs: 12,
});
assert.equal(response.status, 201);
assert.equal(response.statusCode, 201);
assert.equal(response.ok, true);
assert.equal(response.text(), '{"hello":"world"}');
assert.deepEqual(response.json(), { hello: "world" });
assert.deepEqual(response.bytes(), body);
assert.equal(response.arrayBuffer().byteLength, body.byteLength);
assert.equal(response.url, "https://example.com/api");
assert.equal(response.requestId, "req_contract");
assert.equal(response.gatewayVersion, "1.0.0");
assert.equal(response.nodeId, "node-1");
assert.equal(response.elapsedMs, 12);
assert.deepEqual(response.getSetCookie(), ["a=1; Path=/", "b=2; HttpOnly"]);

const binaryBody = new Uint8Array([0, 1, 2, 255]);
const binary = new SpiderProxyResponse({ status: 404, headers: { "content-type": "application/octet-stream" }, body: binaryBody });
assert.equal(binary.ok, false);
assert.deepEqual(binary.bytes(), binaryBody);

const err = errorFromEnvelope({
  code: "RATE_LIMITED",
  statusCode: 429,
  body: new TextEncoder().encode(JSON.stringify({ error: { code: "RATE_LIMITED", message: "slow down", requestId: "req_429", retryable: true } })),
  requestIdHeader: "req_header",
  nodeId: "node-1",
});
assert.ok(err instanceof RateLimitedError);
assert.equal(err.code, "RATE_LIMITED");
assert.equal(err.statusCode, 429);
assert.equal(err.retryable, true);
assert.equal(err.requestId, "req_429");
assert.equal(err.message, "slow down");

console.log("contract response (js): response wrapper, multi set-cookie headers and error envelope checks passed");
