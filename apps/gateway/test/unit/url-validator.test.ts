import { describe, expect, it } from "vitest";
import { validateTargetUrl } from "../../src/security/url-validator";

const opts = { allowedPorts: [80, 443, 8080] };

describe("validateTargetUrl", () => {
  it("accepts normal public URLs", () => {
    const ok = validateTargetUrl("https://example.com/path?q=1", opts);
    expect(ok.ok).toBe(true);
    if (ok.ok) {
      expect(ok.hostname).toBe("example.com");
      expect(ok.port).toBe(443);
    }
    const withPort = validateTargetUrl("http://example.com:8080/x", opts);
    expect(withPort.ok).toBe(true);
  });

  it("rejects malformed URLs and bad schemes", () => {
    for (const bad of [
      "",
      "not a url",
      "ftp://example.com/file",
      "file:///etc/passwd",
      "javascript:alert(1)",
      "gopher://example.com",
      "http://",
      "https://example.com/" + "a".repeat(9000),
      "http://user:pass@example.com/",
      "http://user@example.com/",
      "http://exa mple.com/",
    ]) {
      const result = validateTargetUrl(bad, opts);
      expect(result.ok).toBe(false);
      if (!result.ok) expect(result.code).toBe("INVALID_URL");
    }
  });

  it("blocks private hosts, literal addresses and disallowed ports", () => {
    const blocked = [
      "http://localhost/",
      "http://LOCALHOST./",
      "http://foo.localhost/",
      "http://127.0.0.1/",
      "http://2130706433/",
      "http://0x7f000001/",
      "http://0177.0.0.1/",
      "http://10.0.0.1/",
      "http://172.16.0.1/",
      "http://192.168.1.1/",
      "http://169.254.169.254/latest/meta-data/",
      "http://[::1]/",
      "http://[::ffff:127.0.0.1]/",
      "http://[fd00:ec2::254]/",
      "http://metadata.google.internal/",
      "http://metadata/",
      "http://service.internal/",
      "http://printer.local/",
      "http://example.com:6379/",
      "http://example.com:22/",
      "http://example.com:8081/",
    ];
    for (const url of blocked) {
      const result = validateTargetUrl(url, opts);
      expect(result.ok, url).toBe(false);
      if (!result.ok) expect(result.code).toBe("SSRF_BLOCKED");
    }
  });

  it("allows public IP literals and HTTP port 80", () => {
    expect(validateTargetUrl("http://93.184.216.34/", opts).ok).toBe(true);
    expect(validateTargetUrl("http://[2606:4700:4700::1111]/", opts).ok).toBe(true);
    expect(validateTargetUrl("http://example.com/", opts).ok).toBe(true);
  });
});
