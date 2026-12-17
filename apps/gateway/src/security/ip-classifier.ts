import { isIP } from "node:net";

export interface IpClassification {
  blocked: boolean;
  reason?: string;
}

function parseIpv4(ip: string): number | null {
  const parts = ip.split(".");
  if (parts.length !== 4) return null;
  let value = 0;
  for (const part of parts) {
    if (!/^\d{1,3}$/.test(part)) return null;
    const n = Number(part);
    if (n < 0 || n > 255) return null;
    value = value * 256 + n;
  }
  return value;
}

function inIpv4Range(value: number, base: string, prefix: number): boolean {
  const baseNum = parseIpv4(base);
  if (baseNum === null) return false;
  const mask = prefix === 0 ? 0 : (0xffffffff << (32 - prefix)) >>> 0;
  return ((value & mask) >>> 0) === ((baseNum & mask) >>> 0);
}

export function classifyIpv4(ip: string): IpClassification {
  const value = parseIpv4(ip);
  if (value === null) return { blocked: true, reason: "invalid IPv4 address" };
  const ranges: Array<[string, number, string]> = [
    ["0.0.0.0", 8, "unspecified"],
    ["10.0.0.0", 8, "private"],
    ["100.64.0.0", 10, "carrier-grade NAT"],
    ["127.0.0.0", 8, "loopback"],
    ["169.254.0.0", 16, "link-local"],
    ["172.16.0.0", 12, "private"],
    ["192.0.0.0", 24, "IETF protocol assignment"],
    ["192.0.2.0", 24, "documentation"],
    ["192.88.99.0", 24, "6to4 relay anycast"],
    ["192.168.0.0", 16, "private"],
    ["198.18.0.0", 15, "benchmarking"],
    ["198.51.100.0", 24, "documentation"],
    ["203.0.113.0", 24, "documentation"],
    ["224.0.0.0", 4, "multicast"],
    ["240.0.0.0", 4, "reserved"],
  ];
  for (const [base, prefix, reason] of ranges) {
    if (inIpv4Range(value, base, prefix)) return { blocked: true, reason };
  }
  // Cloud metadata / platform endpoints outside the standard private ranges.
  if (value === parseIpv4("168.63.129.16")) {
    return { blocked: true, reason: "cloud metadata" };
  }
  if (value === 0xffffffff) return { blocked: true, reason: "broadcast" };
  return { blocked: false };
}

function parseIpv6(ip: string): number[] | null {
  let input = ip.toLowerCase();
  const zoneIndex = input.indexOf("%");
  if (zoneIndex >= 0) input = input.slice(0, zoneIndex);
  if (input.length === 0) return null;

  let head: string;
  let tail: string;
  const doubleColon = input.indexOf("::");
  if (doubleColon >= 0) {
    if (input.indexOf("::", doubleColon + 1) >= 0) return null;
    head = input.slice(0, doubleColon);
    tail = input.slice(doubleColon + 2);
  } else {
    head = input;
    tail = "";
  }

  const parseGroups = (segment: string): number[] | null => {
    if (segment === "") return [];
    const out: number[] = [];
    const parts = segment.split(":");
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i]!;
      if (part.includes(".")) {
        if (i !== parts.length - 1) return null;
        const v4 = parseIpv4(part);
        if (v4 === null) return null;
        out.push((v4 >>> 16) & 0xffff, v4 & 0xffff);
      } else {
        if (!/^[0-9a-f]{1,4}$/.test(part)) return null;
        out.push(parseInt(part, 16));
      }
    }
    return out;
  };

  const headGroups = parseGroups(head);
  const tailGroups = parseGroups(tail);
  if (headGroups === null || tailGroups === null) return null;

  if (doubleColon < 0) {
    if (headGroups.length !== 8) return null;
    return headGroups;
  }
  const missing = 8 - headGroups.length - tailGroups.length;
  if (missing < 1) return null;
  return [...headGroups, ...new Array<number>(missing).fill(0), ...tailGroups];
}

function embeddedIpv4(high: number, low: number): string {
  return [high >> 8, high & 0xff, low >> 8, low & 0xff].join(".");
}

export function classifyIpv6(ip: string): IpClassification {
  const g = parseIpv6(ip);
  if (g === null) return { blocked: true, reason: "invalid IPv6 address" };

  // IPv4-mapped ::ffff:0:0/96
  if (g[0] === 0 && g[1] === 0 && g[2] === 0 && g[3] === 0 && g[4] === 0 && g[5] === 0xffff) {
    return classifyIpv4(embeddedIpv4(g[6]!, g[7]!));
  }

  if (g.every((x) => x === 0)) return { blocked: true, reason: "unspecified" };
  if (g.slice(0, 7).every((x) => x === 0) && g[7] === 1) return { blocked: true, reason: "loopback" };

  // Deprecated IPv4-compatible ::/96 (excluding :: and ::1 handled above)
  if (g[0] === 0 && g[1] === 0 && g[2] === 0 && g[3] === 0 && g[4] === 0 && g[5] === 0) {
    return { blocked: true, reason: "IPv4-compatible IPv6 address" };
  }

  if ((g[0]! & 0xfe00) === 0xfc00) return { blocked: true, reason: "unique local" };
  if ((g[0]! & 0xffc0) === 0xfe80) return { blocked: true, reason: "link-local" };
  if ((g[0]! & 0xffc0) === 0xfec0) return { blocked: true, reason: "site-local" };
  if ((g[0]! & 0xff00) === 0xff00) return { blocked: true, reason: "multicast" };
  if (g[0] === 0x0100 && g[1] === 0 && g[2] === 0 && g[3] === 0 && g[4] === 0 && g[5] === 0 && g[6] === 0 && g[7] === 0) {
    return { blocked: true, reason: "discard-only" };
  }
  if (g[0] === 0x2001 && g[1] === 0x0db8) return { blocked: true, reason: "documentation" };
  if (g[0] === 0x2001 && g[1] === 0x0000) return { blocked: true, reason: "Teredo" };
  if ((g[0]! & 0xfff0) === 0x2000 && g[1] === 0x0001 && (g[2]! & 0xfff0) === 0x0000) {
    // 2001::/23 IETF protocol assignments includes Teredo/benchmarking ranges
    if ((g[2]! & 0xf000) === 0x0000) return { blocked: true, reason: "IETF protocol assignment" };
  }
  // NAT64 well-known prefix 64:ff9b::/96 and local-use 64:ff9b:1::/48
  if (g[0] === 0x0064 && g[1] === 0xff9b && g[2] === 0 && g[3] === 0 && g[4] === 0 && g[5] === 0) {
    return classifyIpv4(embeddedIpv4(g[6]!, g[7]!));
  }
  if (g[0] === 0x0064 && g[1] === 0xff9b && g[2] === 0x0001) {
    return { blocked: true, reason: "NAT64 local-use" };
  }
  // 6to4 2002::/16 embeds IPv4 in groups 1-2.
  if (g[0] === 0x2002) {
    return classifyIpv4(embeddedIpv4(g[1]!, g[2]!));
  }
  // 6bone 3ffe::/16
  if (g[0] === 0x3ffe) return { blocked: true, reason: "6bone" };
  return { blocked: false };
}

export function classifyIp(ip: string): IpClassification {
  const version = isIP(ip);
  if (version === 4) return classifyIpv4(ip);
  if (version === 6) return classifyIpv6(ip);
  return { blocked: true, reason: "invalid IP address" };
}

export function isBlockedIp(ip: string): boolean {
  return classifyIp(ip).blocked;
}
