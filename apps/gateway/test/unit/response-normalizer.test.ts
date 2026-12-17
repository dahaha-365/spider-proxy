import { describe, expect, it } from "vitest";
import { normalizeTargetResponse, shouldSendAsText } from "../../src/core/response-normalizer";

const base = { requestId: "req_abc", gatewayVersion: "1.0.0" };

describe("response normalizer", () => {
  it("returns text responses as UTF-8 with isBase64Encoded false", () => {
    const res = normalizeTargetResponse({
      ...base,
      statusCode: 201,
      headers: { "content-type": ["application/json; charset=utf-8"], "set-cookie": [] },
      body: Buffer.from('{"ok":true}'),
    });
    expect(res.statusCode).toBe(201);
    expect(res.isBase64Encoded).toBe(false);
    expect(res.body).toBe('{"ok":true}');
    expect(res.headers["X-SP-Request-Id"]).toBe("req_abc");
    expect(res.headers["X-SP-Gateway-Version"]).toBe("1.0.0");
    expect(res.headers["content-type"]).toBe("application/json; charset=utf-8");
  });

  it("base64-encodes binary responses", () => {
    const bytes = Buffer.from([0, 1, 2, 255, 254, 0, 65]);
    const res = normalizeTargetResponse({
      ...base,
      statusCode: 200,
      headers: { "content-type": ["application/octet-stream"] },
      body: bytes,
    });
    expect(res.isBase64Encoded).toBe(true);
    expect(Buffer.from(res.body, "base64").equals(bytes)).toBe(true);
  });

  it("base64-encodes text content types that are not valid UTF-8", () => {
    expect(shouldSendAsText("text/plain", Buffer.from([0xff, 0xfe]))).toBe(false);
    expect(shouldSendAsText("text/plain", Buffer.from("hello"))).toBe(true);
    expect(shouldSendAsText(undefined, Buffer.from([1, 0, 2]))).toBe(false);
    expect(shouldSendAsText(undefined, Buffer.from("plain"))).toBe(true);
    expect(shouldSendAsText("image/png", Buffer.from("not really"))).toBe(false);
  });

  it("preserves multiple Set-Cookie headers in cookies array", () => {
    const res = normalizeTargetResponse({
      ...base,
      statusCode: 200,
      headers: {
        "content-type": ["text/plain"],
        "set-cookie": ["a=1; Path=/", "b=2; HttpOnly"],
        "x-sp-error-code": ["SPOOF"],
        connection: ["close"],
      },
      body: Buffer.from("ok"),
    });
    expect(res.cookies).toEqual(["a=1; Path=/", "b=2; HttpOnly"]);
    expect(res.headers["set-cookie"]).toBeUndefined();
    expect(res.headers["x-sp-error-code"]).toBeUndefined();
  });
});
