import { describe, expect, it } from "vitest";
import { loadConfig } from "../../src/config/env";

describe("environment configuration", () => {
  it("uses plan defaults when env is empty", () => {
    const cfg = loadConfig({});
    expect(cfg.protocolVersion).toBe("1");
    expect(cfg.gatewayVersion).toBe("1.0.0");
    expect(cfg.legacyEnabled).toBe(true);
    expect(cfg.maxRequestBytes).toBe(4_194_304);
    expect(cfg.maxResponseBytes).toBe(4_194_304);
    expect(cfg.maxRedirects).toBe(5);
    expect(cfg.targetTimeoutMs).toBe(24_000);
    expect(cfg.timestampSkewSeconds).toBe(60);
    expect(cfg.allowedPorts).toEqual([80, 443]);
  });

  it("parses explicit environment values", () => {
    const cfg = loadConfig({
      SP_LEGACY_ENABLED: "false",
      SP_AUTH_KEY_ID: "primary",
      SP_AUTH_SECRET: "secret-1",
      SP_AUTH_KEYS: JSON.stringify({ rotated: "secret-2" }),
      SP_MAX_REQUEST_BYTES: "1024",
      SP_MAX_RESPONSE_BYTES: "2048",
      SP_MAX_REDIRECTS: "2",
      SP_TARGET_TIMEOUT_MS: "5000",
      SP_ALLOWED_PORTS: "80,443,8443",
      SP_LOG_LEVEL: "debug",
    });
    expect(cfg.legacyEnabled).toBe(false);
    expect(cfg.auth.keyId).toBe("primary");
    expect(cfg.auth.secret).toBe("secret-1");
    expect(cfg.auth.keys).toEqual({ rotated: "secret-2", primary: "secret-1" });
    expect(cfg.maxRequestBytes).toBe(1024);
    expect(cfg.maxResponseBytes).toBe(2048);
    expect(cfg.maxRedirects).toBe(2);
    expect(cfg.targetTimeoutMs).toBe(5000);
    expect(cfg.allowedPorts).toEqual([80, 443, 8443]);
    expect(cfg.logLevel).toBe("debug");
  });

  it("clamps hard limits and tolerates malformed values", () => {
    const cfg = loadConfig({
      SP_MAX_REQUEST_BYTES: "999999999",
      SP_MAX_RESPONSE_BYTES: "abc",
      SP_MAX_REDIRECTS: "99",
      SP_TARGET_TIMEOUT_MS: "1",
      SP_AUTH_KEYS: "not-json",
    });
    expect(cfg.maxRequestBytes).toBe(4_194_304);
    expect(cfg.maxResponseBytes).toBe(4_194_304);
    expect(cfg.maxRedirects).toBe(5);
    expect(cfg.targetTimeoutMs).toBe(1000);
    expect(cfg.auth.keys).toEqual({});
  });
});
