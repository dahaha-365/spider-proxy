import { describe, expect, it } from "vitest";
import { GatewayError } from "../../src/core/error-mapper";
import { resolveRedirect, type RedirectState } from "../../src/security/redirect-guard";

const state: RedirectState = {
  url: new URL("https://example.com/start"),
  method: "POST",
  headers: { "content-type": "application/json", authorization: "Bearer t", cookie: "s=1", "x-keep": "1" },
  body: Buffer.from("{}"),
};

const base = {
  state,
  followRedirects: true,
  maxRedirects: 5,
  redirectCount: 0,
  allowedPorts: [80, 443],
};

function expectRedirectError(fn: () => unknown): GatewayError {
  try {
    fn();
  } catch (err) {
    expect(err).toBeInstanceOf(GatewayError);
    expect((err as GatewayError).code).toBe("TARGET_REDIRECT_BLOCKED");
    return err as GatewayError;
  }
  throw new Error("expected redirect error");
}

describe("redirect guard", () => {
  it("returns 3xx as response when following is disabled or Location missing", () => {
    expect(resolveRedirect({ ...base, statusCode: 302, location: "https://example.com/next", followRedirects: false })).toEqual({ type: "response" });
    expect(resolveRedirect({ ...base, statusCode: 302, location: undefined })).toEqual({ type: "response" });
    expect(resolveRedirect({ ...base, statusCode: 200, location: "https://example.com/next" })).toEqual({ type: "response" });
  });

  it("follows a same-origin relative redirect, preserving method and body for 307", () => {
    const result = resolveRedirect({ ...base, statusCode: 307, location: "/next" });
    expect(result.type).toBe("follow");
    if (result.type === "follow") {
      expect(result.redirectCount).toBe(1);
      expect(result.state.url.href).toBe("https://example.com/next");
      expect(result.state.method).toBe("POST");
      expect(result.state.body?.toString()).toBe("{}");
      expect(result.state.headers["authorization"]).toBe("Bearer t");
    }
  });

  it("rewrites 303 to GET and drops the body", () => {
    const result = resolveRedirect({ ...base, statusCode: 303, location: "https://example.com/next" });
    expect(result.type).toBe("follow");
    if (result.type === "follow") {
      expect(result.state.method).toBe("GET");
      expect(result.state.body).toBeNull();
      expect(result.state.headers["content-type"]).toBeUndefined();
    }
  });

  it("rewrites POST on 301/302 to GET and keeps other methods", () => {
    const r302 = resolveRedirect({ ...base, statusCode: 302, location: "/next" });
    if (r302.type === "follow") {
      expect(r302.state.method).toBe("GET");
      expect(r302.state.body).toBeNull();
    }
    const r301Get = resolveRedirect({
      ...base,
      state: { ...state, method: "GET", body: null },
      statusCode: 301,
      location: "/next",
    });
    if (r301Get.type === "follow") {
      expect(r301Get.state.method).toBe("GET");
    }
  });

  it("strips credentials on cross-origin redirects", () => {
    const result = resolveRedirect({ ...base, statusCode: 302, location: "https://other.example.com/next" });
    expect(result.type).toBe("follow");
    if (result.type === "follow") {
      expect(result.state.headers["authorization"]).toBeUndefined();
      expect(result.state.headers["cookie"]).toBeUndefined();
      expect(result.state.headers["x-keep"]).toBe("1");
    }
  });

  it("rejects redirects to blocked targets", () => {
    for (const location of [
      "http://127.0.0.1/",
      "http://169.254.169.254/latest/meta-data/",
      "http://localhost/",
      "http://[::1]/",
      "https://example.com:6379/",
      "file:///etc/passwd",
      "http://user:pass@example.com/",
      "https://10.0.0.1/",
    ]) {
      expectRedirectError(() => resolveRedirect({ ...base, statusCode: 302, location }));
    }
  });

  it("rejects when max redirects exceeded", () => {
    expectRedirectError(() => resolveRedirect({ ...base, statusCode: 302, location: "/next", redirectCount: 5, maxRedirects: 5 }));
    expectRedirectError(() => resolveRedirect({ ...base, statusCode: 302, location: "http://[::invalid", redirectCount: 0 }));
  });
});
