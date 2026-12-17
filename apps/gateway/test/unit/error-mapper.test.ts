import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { GatewayError, errorInfo, errorResponse, toErrorEnvelope } from "../../src/core/error-mapper";

interface ErrorVector {
  code: string;
  httpStatus: number;
  retryable: boolean;
  canRetry: boolean;
  canSwitchNode: boolean;
  exception: string;
}

const vectors = JSON.parse(
  readFileSync(resolve(__dirname, "../../../../packages/protocol/test-vectors/errors.json"), "utf8"),
) as { version: number; errors: ErrorVector[] };

describe("error mapping table", () => {
  it("matches every shared error vector", () => {
    expect(vectors.version).toBe(1);
    expect(vectors.errors.length).toBe(17);
    for (const v of vectors.errors) {
      const info = errorInfo(v.code as never);
      expect(info.httpStatus, v.code).toBe(v.httpStatus);
      expect(info.retryable, v.code).toBe(v.retryable);
      expect(info.canRetry, v.code).toBe(v.canRetry);
      expect(info.canSwitchNode, v.code).toBe(v.canSwitchNode);
      expect(info.exception, v.code).toBe(v.exception);
    }
  });

  it("builds the JSON error envelope and response headers", () => {
    const err = new GatewayError("TARGET_TIMEOUT", "Target request timed out");
    expect(toErrorEnvelope(err, "req_123")).toEqual({
      error: { code: "TARGET_TIMEOUT", message: "Target request timed out", requestId: "req_123", retryable: true },
    });
    const res = errorResponse(err, "req_123", "1.0.0");
    expect(res.statusCode).toBe(504);
    expect(res.isBase64Encoded).toBe(false);
    expect(res.headers).toMatchObject({
      "Content-Type": "application/json",
      "X-SP-Error-Code": "TARGET_TIMEOUT",
      "X-SP-Request-Id": "req_123",
      "X-SP-Gateway-Version": "1.0.0",
    });
    expect(JSON.parse(res.body as string)).toEqual({
      error: { code: "TARGET_TIMEOUT", message: "Target request timed out", requestId: "req_123", retryable: true },
    });
  });
});
