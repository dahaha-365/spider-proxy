import { isIP } from "node:net";
import { isBlockedIp } from "./ip-classifier";

export interface UrlValidationOptions {
  allowedPorts: number[];
}

export type UrlValidationResult =
  | { ok: true; url: URL; hostname: string; port: number }
  | { ok: false; code: "INVALID_URL" | "SSRF_BLOCKED"; message: string };

const MAX_URL_LENGTH = 8192;

const BLOCKED_HOSTNAMES = new Set([
  "localhost",
  "metadata",
  "metadata.google.internal",
  "metadata.goog",
  "instance-data",
  "instance-data.ec2.internal",
  "metadata.azure.com",
]);

const BLOCKED_HOST_SUFFIXES = [".localhost", ".local", ".internal", ".home.arpa"];

export function normalizeHostname(hostname: string): string {
  let host = hostname.toLowerCase();
  if (host.startsWith("[") && host.endsWith("]")) host = host.slice(1, -1);
  while (host.length > 1 && host.endsWith(".")) host = host.slice(0, -1);
  return host;
}

export function isBlockedHostname(hostname: string): boolean {
  const host = normalizeHostname(hostname);
  if (host.length === 0) return true;
  if (BLOCKED_HOSTNAMES.has(host)) return true;
  for (const suffix of BLOCKED_HOST_SUFFIXES) {
    if (host.endsWith(suffix)) return true;
  }
  return false;
}

export function validateTargetUrl(rawUrl: string, options: UrlValidationOptions): UrlValidationResult {
  if (typeof rawUrl !== "string" || rawUrl.length === 0) {
    return { ok: false, code: "INVALID_URL", message: "URL must be a non-empty string" };
  }
  if (rawUrl.length > MAX_URL_LENGTH) {
    return { ok: false, code: "INVALID_URL", message: "URL exceeds maximum length" };
  }
  if (/[\u0000-\u001f\u007f\s]/.test(rawUrl.trim())) {
    return { ok: false, code: "INVALID_URL", message: "URL contains forbidden characters" };
  }

  let url: URL;
  try {
    url = new URL(rawUrl);
  } catch {
    return { ok: false, code: "INVALID_URL", message: "Malformed URL" };
  }

  if (url.protocol !== "http:" && url.protocol !== "https:") {
    return { ok: false, code: "INVALID_URL", message: "Only http and https URLs are allowed" };
  }
  if (url.username !== "" || url.password !== "") {
    return { ok: false, code: "INVALID_URL", message: "URL credentials are not allowed" };
  }

  const hostname = normalizeHostname(url.hostname);
  if (hostname.length === 0) {
    return { ok: false, code: "INVALID_URL", message: "URL must include a hostname" };
  }

  const port = url.port !== "" ? Number(url.port) : url.protocol === "https:" ? 443 : 80;
  if (!Number.isInteger(port) || port < 1 || port > 65535 || !options.allowedPorts.includes(port)) {
    return { ok: false, code: "SSRF_BLOCKED", message: "Target port is not allowed" };
  }

  if (isBlockedHostname(hostname)) {
    return { ok: false, code: "SSRF_BLOCKED", message: "Target hostname is blocked" };
  }

  if (isIP(hostname) !== 0 && isBlockedIp(hostname)) {
    return { ok: false, code: "SSRF_BLOCKED", message: "Target address is blocked" };
  }

  return { ok: true, url, hostname, port };
}
