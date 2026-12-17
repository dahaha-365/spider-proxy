export interface PolicyMatchEntry {
  domain: string;
  match?: "exact" | "suffix" | string;
}

export function normalizeHostname(hostname: string): string {
  return hostname.toLowerCase().replace(/\.+$/, "");
}

/**
 * Selects the domain policy for a hostname.
 * Exact matches win over suffix matches; among suffix matches the longest
 * domain wins; remaining ties keep the first policy in file order.
 */
export function matchPolicy<T extends PolicyMatchEntry>(
  policies: readonly T[],
  hostname: string,
): T | null {
  const host = normalizeHostname(hostname);
  let exact: T | null = null;
  let suffix: T | null = null;
  let suffixLength = -1;

  for (const policy of policies) {
    if (!policy || typeof policy.domain !== "string" || policy.domain.length === 0) continue;
    const domain = normalizeHostname(policy.domain);
    if (domain.length === 0) continue;
    const kind = policy.match ?? "suffix";
    if (kind === "exact") {
      if (host === domain && exact === null) {
        exact = policy;
      }
      continue;
    }
    if (domain.length < suffixLength) continue;
    const matches = host === domain || host.endsWith("." + domain);
    if (matches && domain.length > suffixLength) {
      suffix = policy;
      suffixLength = domain.length;
    }
  }

  return exact ?? suffix;
}
