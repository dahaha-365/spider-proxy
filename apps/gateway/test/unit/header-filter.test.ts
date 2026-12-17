import { describe, expect, it } from "vitest";
import { filterRequestHeaders, filterResponseHeaders } from "../../src/security/header-filter";

describe("header filtering", () => {
  it("strips hop-by-hop, connection-named, transport and proxy headers", () => {
    const out = filterRequestHeaders({
      Host: "gateway.example",
      "Content-Length": "10",
      Connection: "keep-alive, X-Custom-Hop",
      "X-Custom-Hop": "drop-me",
      "Keep-Alive": "timeout=5",
      "Proxy-Authorization": "Basic abc",
      "Proxy-Authenticate": "Basic",
      TE: "trailers",
      Trailer: "Expires",
      "Transfer-Encoding": "chunked",
      Upgrade: "websocket",
      "X-SP-Signature": "secret",
      "X-SP-Key-Id": "key",
      "X-SP-Version": "1",
      Proxytourl: "https://evil.test",
      "X-Forwarded-For": "1.2.3.4",
      "X-Real-IP": "1.2.3.4",
      Via: "1.1 gateway",
      "X-Amzn-Trace-Id": "Root=1",
      "CF-Connecting-IP": "1.2.3.4",
      "X-Appengine-Country": "US",
      "User-Agent": "MyCrawler/1.0",
      "X-Business": "keep",
      Cookie: "a=1; b=2",
    });
    expect(out).toEqual({
      "x-business": "keep",
      "user-agent": "MyCrawler/1.0",
      cookie: "a=1; b=2",
    });
  });

  it("lowercases header names and deduplicates case-insensitively", () => {
    const out = filterRequestHeaders({ "User-Agent": "a", "user-agent": "b" });
    expect(out).toEqual({ "user-agent": "b" });
  });

  it("filters responses and preserves multiple Set-Cookie values separately", () => {
    const out = filterResponseHeaders({
      "Content-Type": ["text/html"],
      Connection: ["close", "X-Hop"],
      "X-Hop": ["gone"],
      "Transfer-Encoding": ["chunked"],
      "X-SP-Error-Code": ["AUTH_FAILED"],
      "Set-Cookie": ["a=1; Path=/", "b=2; HttpOnly", "c=3; Secure"],
      "X-Other": ["one", "two"],
    });
    expect(out.setCookies).toEqual(["a=1; Path=/", "b=2; HttpOnly", "c=3; Secure"]);
    expect(out.headers).toEqual({
      "content-type": "text/html",
      "x-other": "one, two",
    });
  });
});
