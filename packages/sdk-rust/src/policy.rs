//! Domain policy matching and effective request settings.

use url::Url;

use crate::config::{MatchKind, Policy, PolicyDefaults, Strategy};
use crate::error::ProxyError;

/// Lowercase the hostname and strip any trailing dot.
pub fn normalize_hostname(hostname: &str) -> String {
    hostname.trim_end_matches('.').to_lowercase()
}

/// Extract and normalise the hostname of a target URL.
pub fn hostname_from_url(url: &str) -> Result<String, ProxyError> {
    let parsed = Url::parse(url)
        .map_err(|err| ProxyError::from_code("INVALID_URL", format!("invalid URL: {err}"), None))?;
    let host = parsed.host_str().ok_or_else(|| {
        ProxyError::from_code("INVALID_URL", "URL does not contain a hostname", None)
    })?;
    Ok(normalize_hostname(host))
}

fn suffix_matches(host: &str, domain: &str) -> bool {
    if host == domain {
        return true;
    }
    if host.len() <= domain.len() {
        return false;
    }
    let boundary = host.len() - domain.len() - 1;
    host.as_bytes()[boundary] == b'.' && host.ends_with(domain)
}

impl Policy {
    /// Check whether a hostname matches this policy. DNS label boundaries are
    /// enforced for suffix matches.
    pub fn matches_hostname(&self, hostname: &str) -> bool {
        let host = normalize_hostname(hostname);
        let domain = normalize_hostname(&self.domain);
        if domain.is_empty() {
            return false;
        }
        match self.match_kind {
            MatchKind::Exact => host == domain,
            MatchKind::Suffix => suffix_matches(&host, &domain),
        }
    }
}

/// Select the matching policy: exact matches take precedence, then the longest
/// suffix match; remaining ties keep the first policy in file order.
pub fn match_policy<'a>(policies: &'a [Policy], hostname: &str) -> Option<&'a Policy> {
    let host = normalize_hostname(hostname);
    let mut exact: Option<&Policy> = None;
    let mut suffix: Option<(&Policy, usize)> = None;
    for policy in policies {
        let domain = normalize_hostname(&policy.domain);
        if domain.is_empty() {
            continue;
        }
        match policy.match_kind {
            MatchKind::Exact => {
                if host == domain && exact.is_none() {
                    exact = Some(policy);
                }
            }
            MatchKind::Suffix => {
                if suffix_matches(&host, &domain) {
                    let domain_len = domain.len();
                    if suffix.map_or(true, |(_, best_len)| domain_len > best_len) {
                        suffix = Some((policy, domain_len));
                    }
                }
            }
        }
    }
    exact.or_else(|| suffix.map(|(policy, _)| policy))
}

pub(crate) struct EffectiveSettings {
    pub strategy: Strategy,
    pub timeout_ms: u64,
    pub max_retries: u32,
    pub affinity: bool,
    pub preferred_regions: Vec<String>,
}

pub(crate) fn resolve_effective_settings(
    policy_defaults: &PolicyDefaults,
    matched_policy: Option<&Policy>,
    request_strategy: Option<Strategy>,
    request_timeout_ms: Option<u64>,
    request_max_retries: Option<u32>,
) -> EffectiveSettings {
    let strategy = request_strategy.unwrap_or_else(|| {
        matched_policy
            .map(|policy| policy.strategy)
            .unwrap_or(policy_defaults.strategy)
    });
    let timeout_ms = request_timeout_ms.unwrap_or_else(|| {
        matched_policy
            .map(|policy| policy.timeout_ms)
            .unwrap_or(policy_defaults.timeout_ms)
    });
    let max_retries = request_max_retries.unwrap_or_else(|| {
        matched_policy
            .map(|policy| policy.max_retries)
            .unwrap_or(policy_defaults.max_retries)
    });
    let affinity = matched_policy
        .map(|policy| policy.affinity)
        .unwrap_or(policy_defaults.affinity);
    let preferred_regions = matched_policy
        .map(|policy| policy.preferred_regions.clone())
        .unwrap_or_default();
    EffectiveSettings {
        strategy,
        timeout_ms,
        max_retries,
        affinity,
        preferred_regions,
    }
}
