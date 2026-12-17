import assert from "node:assert/strict";
import { readJson, test } from "./harness.ts";
import {
  AuthenticationError,
  ERROR_TABLE,
  GatewayError,
  InvalidRequestError,
  NON_HEALTH_ERROR_CODES,
  NoHealthyNodesError,
  PayloadTooLargeError,
  RateLimitedError,
  SecurityError,
  SpiderProxyError,
  UpstreamError,
  createErrorFromCode,
  errorFromEnvelope,
  errorInfo,
} from "../src/index.ts";

const CLASS_BY_NAME: Record<string, new (...args: any[]) => SpiderProxyError> = {
  SpiderProxyError,
  AuthenticationError,
  InvalidRequestError,
  SecurityError,
  PayloadTooLargeError,
  UpstreamError,
  RateLimitedError,
  GatewayError,
};

test("errors: errors.json table matches SDK metadata and exception mapping", () => {
  const entries = readJson("packages/protocol/test-vectors/errors.json").errors as Array<{
    code: string;
    httpStatus: number;
    retryable: boolean;
    canRetry: boolean;
    canSwitchNode: boolean;
    exception: string;
  }>;
  assert.equal(Object.keys(ERROR_TABLE).length, entries.length);
  for (const entry of entries) {
    const info = errorInfo(entry.code);
    assert.deepEqual(info, entry, "table entry " + entry.code);
    const ErrorClass = CLASS_BY_NAME[entry.exception];
    assert.ok(ErrorClass, "mapped exception class " + entry.exception);
    const err = createErrorFromCode(entry.code, "boom");
    assert.ok(err instanceof ErrorClass, entry.code + " should be " + entry.exception);
    assert.ok(err instanceof SpiderProxyError);
    assert.equal(err.code, entry.code);
    assert.equal(err.statusCode, entry.httpStatus);
    assert.equal(err.retryable, entry.retryable);
    assert.equal(err.requestId, null);
  }
});

test("errors: unknown code maps to GatewayError", () => {
  const err = createErrorFromCode("SOMETHING_NEW", "unexpected", { statusCode: 599 });
  assert.ok(err instanceof GatewayError);
  assert.equal(err.code, "SOMETHING_NEW");
  assert.equal(err.statusCode, 599);
  assert.equal(err.retryable, false);
});

test("errors: errorFromEnvelope parses envelope fields and header fallbacks", () => {
  const entries = readJson("packages/protocol/test-vectors/errors.json").errors as Array<{
    code: string;
    httpStatus: number;
    retryable: boolean;
    exception: string;
  }>;
  for (const entry of entries) {
    const body = JSON.stringify({
      error: {
        code: entry.code,
        message: "message for " + entry.code,
        requestId: "req_envelope",
        retryable: entry.retryable,
      },
    });
    const err = errorFromEnvelope({
      code: entry.code,
      statusCode: entry.httpStatus,
      body: new TextEncoder().encode(body),
      requestIdHeader: "req_header",
      nodeId: "node-a",
    });
    const ErrorClass = CLASS_BY_NAME[entry.exception]!;
    assert.ok(err instanceof ErrorClass);
    assert.equal(err.code, entry.code);
    assert.equal(err.message, "message for " + entry.code);
    assert.equal(err.requestId, "req_envelope");
    assert.equal(err.retryable, entry.retryable);
    assert.equal(err.statusCode, entry.httpStatus);
    assert.equal(err.nodeId, "node-a");
  }
  const fallback = errorFromEnvelope({
    code: "RATE_LIMITED",
    statusCode: 429,
    body: new TextEncoder().encode("not json"),
    requestIdHeader: "req_fallback",
  });
  assert.ok(fallback instanceof RateLimitedError);
  assert.equal(fallback.requestId, "req_fallback");
  assert.equal(fallback.message, "RATE_LIMITED");
});

test("errors: non-health error codes match the protocol list", () => {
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
  ]) {
    assert.equal(NON_HEALTH_ERROR_CODES.has(code), true, code);
  }
  assert.equal(NON_HEALTH_ERROR_CODES.has("TARGET_CONNECT_FAILED"), false);
  assert.equal(NON_HEALTH_ERROR_CODES.has("RATE_LIMITED"), false);
  assert.equal(NON_HEALTH_ERROR_CODES.has("GATEWAY_INTERNAL_ERROR"), false);
});

test("errors: NoHealthyNodesError is a SpiderProxyError", () => {
  const err = new NoHealthyNodesError();
  assert.ok(err instanceof SpiderProxyError);
  assert.equal(err.code, "NO_HEALTHY_NODES");
  assert.equal(err.retryable, false);
});
