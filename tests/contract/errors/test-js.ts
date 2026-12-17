import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  ERROR_TABLE,
  AuthenticationError,
  GatewayError,
  InvalidRequestError,
  PayloadTooLargeError,
  RateLimitedError,
  SecurityError,
  SpiderProxyError,
  UpstreamError,
  createErrorFromCode,
  errorInfo,
} from "../../../packages/sdk-js/src/index.ts";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const entries = JSON.parse(
  readFileSync(resolve(repoRoot, "packages/protocol/test-vectors/errors.json"), "utf8"),
).errors as Array<{
  code: string;
  httpStatus: number;
  retryable: boolean;
  canRetry: boolean;
  canSwitchNode: boolean;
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

let checks = 0;
assert.equal(Object.keys(ERROR_TABLE).length, entries.length);
for (const entry of entries) {
  assert.deepEqual(errorInfo(entry.code), entry, entry.code + " metadata");
  const err = createErrorFromCode(entry.code, "contract");
  const ErrorClass = classes[entry.exception]!;
  assert.ok(err instanceof ErrorClass, entry.code + " class " + entry.exception);
  assert.ok(err instanceof SpiderProxyError);
  assert.equal(err.code, entry.code);
  assert.equal(err.statusCode, entry.httpStatus);
  assert.equal(err.retryable, entry.retryable);
  checks += 4;
}
console.log("contract errors (js): " + String(checks) + " checks passed across " + String(entries.length) + " error codes");
