//! YAML configuration loading and cross-SDK normalisation per
//! `docs/configuration.md`.

use std::collections::HashSet;
use std::fmt;
use std::fs;
use std::path::{Path, PathBuf};
use std::str::FromStr;

use serde::{Deserialize, Serialize};

use crate::error::ProxyError;
use crate::models::ProxyNode;

/// Node selection strategy.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "snake_case")]
pub enum Strategy {
    #[default]
    Auto,
    RoundRobin,
    Random,
    WeightedRandom,
    LowestLatency,
    HighestSuccessRate,
}

impl Strategy {
    pub fn as_str(&self) -> &'static str {
        match self {
            Strategy::Auto => "auto",
            Strategy::RoundRobin => "round_robin",
            Strategy::Random => "random",
            Strategy::WeightedRandom => "weighted_random",
            Strategy::LowestLatency => "lowest_latency",
            Strategy::HighestSuccessRate => "highest_success_rate",
        }
    }
}

impl fmt::Display for Strategy {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

impl FromStr for Strategy {
    type Err = String;

    fn from_str(value: &str) -> Result<Self, Self::Err> {
        match value {
            "auto" => Ok(Strategy::Auto),
            "round_robin" => Ok(Strategy::RoundRobin),
            "random" => Ok(Strategy::Random),
            "weighted_random" => Ok(Strategy::WeightedRandom),
            "lowest_latency" => Ok(Strategy::LowestLatency),
            "highest_success_rate" => Ok(Strategy::HighestSuccessRate),
            other => Err(format!("unknown strategy: {other}")),
        }
    }
}

/// Domain policy match mode.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "lowercase")]
pub enum MatchKind {
    Exact,
    #[default]
    Suffix,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct ConcurrencyConfig {
    pub max_global: u32,
    pub max_per_node: u32,
}

impl Default for ConcurrencyConfig {
    fn default() -> Self {
        ConcurrencyConfig {
            max_global: 20,
            max_per_node: 5,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct ClientConfig {
    pub timeout_ms: u64,
    pub max_retries: u32,
    pub strict: bool,
    pub strategy: Strategy,
    pub concurrency: ConcurrencyConfig,
}

impl Default for ClientConfig {
    fn default() -> Self {
        ClientConfig {
            timeout_ms: 25000,
            max_retries: 2,
            strict: true,
            strategy: Strategy::Auto,
            concurrency: ConcurrencyConfig::default(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct AuthConfig {
    pub key_id: String,
    pub secret_env: String,
    pub secret: Option<String>,
}

impl Default for AuthConfig {
    fn default() -> Self {
        AuthConfig {
            key_id: String::new(),
            secret_env: "SPIDER_PROXY_SECRET".to_string(),
            secret: None,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct SchedulerConfig {
    pub min_samples: u32,
    pub sample_window: usize,
    pub failure_threshold: f64,
    pub cooldown_ms: u64,
    pub recovery_successes: u32,
    pub target_latency_ms: f64,
    pub latency_alpha: f64,
    pub beta_alpha: f64,
    pub beta_beta: f64,
    pub open_after_consecutive_failures: u32,
}

impl Default for SchedulerConfig {
    fn default() -> Self {
        SchedulerConfig {
            min_samples: 5,
            sample_window: 100,
            failure_threshold: 0.5,
            cooldown_ms: 30000,
            recovery_successes: 3,
            target_latency_ms: 1000.0,
            latency_alpha: 0.2,
            beta_alpha: 1.0,
            beta_beta: 1.0,
            open_after_consecutive_failures: 3,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct HealthConfig {
    pub active_probe: bool,
    pub passive_tracking: bool,
}

impl Default for HealthConfig {
    fn default() -> Self {
        HealthConfig {
            active_probe: false,
            passive_tracking: true,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct RetryConfig {
    pub retryable_methods: Vec<String>,
    pub retryable_statuses: Vec<u16>,
    pub max_attempts: u32,
    pub backoff_base_ms: u64,
    pub backoff_max_ms: u64,
    pub jitter: bool,
}

impl Default for RetryConfig {
    fn default() -> Self {
        RetryConfig {
            retryable_methods: vec!["GET".to_string(), "HEAD".to_string(), "OPTIONS".to_string()],
            retryable_statuses: vec![408, 425, 429, 500, 502, 503, 504],
            max_attempts: 3,
            backoff_base_ms: 200,
            backoff_max_ms: 3000,
            jitter: true,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase", deny_unknown_fields)]
pub struct LoggingConfig {
    pub level: String,
    pub request_metrics: bool,
    pub sensitive_headers: bool,
}

impl Default for LoggingConfig {
    fn default() -> Self {
        LoggingConfig {
            level: "INFO".to_string(),
            request_metrics: true,
            sensitive_headers: false,
        }
    }
}

/// Normalised main configuration (all defaults applied).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct SpiderProxyConfig {
    pub version: u32,
    #[serde(default)]
    pub client: ClientConfig,
    pub auth: AuthConfig,
    #[serde(default)]
    pub nodes_file: Option<String>,
    #[serde(default)]
    pub policies_file: Option<String>,
    #[serde(default)]
    pub scheduler: SchedulerConfig,
    #[serde(default)]
    pub health: HealthConfig,
    #[serde(default)]
    pub retry: RetryConfig,
    #[serde(default)]
    pub logging: LoggingConfig,
}

impl Default for SpiderProxyConfig {
    fn default() -> Self {
        SpiderProxyConfig {
            version: 1,
            client: ClientConfig::default(),
            auth: AuthConfig::default(),
            nodes_file: None,
            policies_file: None,
            scheduler: SchedulerConfig::default(),
            health: HealthConfig::default(),
            retry: RetryConfig::default(),
            logging: LoggingConfig::default(),
        }
    }
}

/// Effective policy defaults after applying fallbacks to client settings.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PolicyDefaults {
    pub strategy: Strategy,
    pub timeout_ms: u64,
    pub max_retries: u32,
    pub affinity: bool,
}

/// A resolved domain policy with all defaults applied.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Policy {
    pub domain: String,
    #[serde(rename = "match")]
    pub match_kind: MatchKind,
    pub strategy: Strategy,
    pub timeout_ms: u64,
    pub max_retries: u32,
    pub affinity: bool,
    pub preferred_regions: Vec<String>,
}

impl Policy {
    /// Build a policy with builtin defaults for everything except domain/match.
    pub fn new(domain: impl Into<String>, match_kind: MatchKind) -> Self {
        Policy {
            domain: domain.into(),
            match_kind,
            strategy: Strategy::Auto,
            timeout_ms: 25000,
            max_retries: 2,
            affinity: false,
            preferred_regions: Vec::new(),
        }
    }
}

/// Fully resolved configuration (main config + nodes + policies).
#[derive(Debug, Clone, Serialize)]
pub struct ResolvedConfig {
    pub config: SpiderProxyConfig,
    pub nodes: Vec<ProxyNode>,
    #[serde(rename = "policyDefaults")]
    pub policy_defaults: PolicyDefaults,
    pub policies: Vec<Policy>,
    #[serde(skip)]
    pub policy_version: u32,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct NodesFile {
    version: u32,
    nodes: Vec<ProxyNode>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub(crate) struct PolicyDefaultsRaw {
    #[serde(default)]
    strategy: Option<Strategy>,
    #[serde(default)]
    timeout_ms: Option<u64>,
    #[serde(default)]
    max_retries: Option<u32>,
    #[serde(default)]
    affinity: Option<bool>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub(crate) struct PolicyEntryRaw {
    domain: String,
    #[serde(rename = "match", default)]
    match_kind: Option<MatchKind>,
    #[serde(default)]
    strategy: Option<Strategy>,
    #[serde(default)]
    timeout_ms: Option<u64>,
    #[serde(default)]
    max_retries: Option<u32>,
    #[serde(default)]
    affinity: Option<bool>,
    #[serde(default)]
    preferred_regions: Option<Vec<String>>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub(crate) struct PoliciesFileRaw {
    version: u32,
    #[serde(default)]
    defaults: PolicyDefaultsRaw,
    #[serde(default)]
    policies: Vec<PolicyEntryRaw>,
}

pub(crate) struct ConfigParts {
    pub config: SpiderProxyConfig,
    pub nodes: Vec<ProxyNode>,
    pub policies_file: Option<PoliciesFileRaw>,
    pub policy_version: u32,
}

pub(crate) fn validate_config(config: &SpiderProxyConfig) -> Result<(), ProxyError> {
    if config.version != 1 {
        return Err(ProxyError::config(format!(
            "unsupported config version: {} (expected 1)",
            config.version
        )));
    }
    if config.auth.key_id.trim().is_empty() {
        return Err(ProxyError::config("auth.keyId must be a non-empty string"));
    }
    if config.retry.max_attempts == 0 {
        return Err(ProxyError::config("retry.maxAttempts must be at least 1"));
    }
    if config.scheduler.sample_window == 0 {
        return Err(ProxyError::config(
            "scheduler.sampleWindow must be at least 1",
        ));
    }
    if config.scheduler.min_samples == 0 {
        return Err(ProxyError::config(
            "scheduler.minSamples must be at least 1",
        ));
    }
    if config.scheduler.recovery_successes == 0 {
        return Err(ProxyError::config(
            "scheduler.recoverySuccesses must be at least 1",
        ));
    }
    if config.scheduler.open_after_consecutive_failures == 0 {
        return Err(ProxyError::config(
            "scheduler.openAfterConsecutiveFailures must be at least 1",
        ));
    }
    Ok(())
}

pub(crate) fn validate_nodes(nodes: &[ProxyNode]) -> Result<(), ProxyError> {
    let mut seen = HashSet::new();
    for node in nodes {
        if node.id.trim().is_empty() {
            return Err(ProxyError::config("node id must be a non-empty string"));
        }
        if !seen.insert(node.id.clone()) {
            return Err(ProxyError::config(format!(
                "duplicate node id: {}",
                node.id
            )));
        }
        let endpoint = node.endpoint.trim();
        if !(endpoint.starts_with("http://") || endpoint.starts_with("https://")) {
            return Err(ProxyError::config(format!(
                "node {} endpoint must start with http:// or https://",
                node.id
            )));
        }
        if !node.weight.is_finite() || node.weight < 0.0 || node.weight > 1000.0 {
            return Err(ProxyError::config(format!(
                "node {} weight must be between 0 and 1000",
                node.id
            )));
        }
    }
    Ok(())
}

fn resolve_file_path(base_dir: &Path, file: &str) -> PathBuf {
    let path = Path::new(file);
    if path.is_absolute() {
        path.to_path_buf()
    } else {
        base_dir.join(path)
    }
}

fn load_nodes_file(base_dir: &Path, file: &str) -> Result<Vec<ProxyNode>, ProxyError> {
    let path = resolve_file_path(base_dir, file);
    let content = fs::read_to_string(&path).map_err(|err| {
        ProxyError::config(format!(
            "failed to read nodes file {}: {err}",
            path.display()
        ))
    })?;
    let parsed: NodesFile = serde_yaml::from_str(&content).map_err(|err| {
        ProxyError::config(format!(
            "failed to parse nodes file {}: {err}",
            path.display()
        ))
    })?;
    if parsed.version != 1 {
        return Err(ProxyError::config(format!(
            "unsupported nodes file version: {} (expected 1)",
            parsed.version
        )));
    }
    validate_nodes(&parsed.nodes)?;
    Ok(parsed.nodes)
}

fn load_policies_file(base_dir: &Path, file: &str) -> Result<PoliciesFileRaw, ProxyError> {
    let path = resolve_file_path(base_dir, file);
    let content = fs::read_to_string(&path).map_err(|err| {
        ProxyError::config(format!(
            "failed to read policies file {}: {err}",
            path.display()
        ))
    })?;
    let parsed: PoliciesFileRaw = serde_yaml::from_str(&content).map_err(|err| {
        ProxyError::config(format!(
            "failed to parse policies file {}: {err}",
            path.display()
        ))
    })?;
    if parsed.version != 1 {
        return Err(ProxyError::config(format!(
            "unsupported policies file version: {} (expected 1)",
            parsed.version
        )));
    }
    Ok(parsed)
}

pub(crate) fn load_config_parts_str(
    yaml: &str,
    base_dir: &Path,
) -> Result<ConfigParts, ProxyError> {
    let config: SpiderProxyConfig = serde_yaml::from_str(yaml)
        .map_err(|err| ProxyError::config(format!("failed to parse config: {err}")))?;
    if config.version != 1 {
        return Err(ProxyError::config(format!(
            "unsupported config version: {} (expected 1)",
            config.version
        )));
    }
    let nodes = match &config.nodes_file {
        Some(file) => load_nodes_file(base_dir, file)?,
        None => Vec::new(),
    };
    let (policies_file, policy_version) = match &config.policies_file {
        Some(file) => {
            let raw = load_policies_file(base_dir, file)?;
            let version = raw.version;
            (Some(raw), version)
        }
        None => (None, 1),
    };
    Ok(ConfigParts {
        config,
        nodes,
        policies_file,
        policy_version,
    })
}

pub(crate) fn load_config_parts_file(path: &Path) -> Result<ConfigParts, ProxyError> {
    let content = fs::read_to_string(path).map_err(|err| {
        ProxyError::config(format!(
            "failed to read config file {}: {err}",
            path.display()
        ))
    })?;
    let base_dir = path.parent().unwrap_or_else(|| Path::new("."));
    load_config_parts_str(&content, base_dir)
}

pub(crate) fn resolve_policy_defaults(
    config: &SpiderProxyConfig,
    policies_file: Option<&PoliciesFileRaw>,
) -> PolicyDefaults {
    let defaults = policies_file.map(|file| &file.defaults);
    PolicyDefaults {
        strategy: defaults
            .and_then(|d| d.strategy)
            .unwrap_or(config.client.strategy),
        timeout_ms: defaults
            .and_then(|d| d.timeout_ms)
            .unwrap_or(config.client.timeout_ms),
        max_retries: defaults
            .and_then(|d| d.max_retries)
            .unwrap_or(config.client.max_retries),
        affinity: defaults.and_then(|d| d.affinity).unwrap_or(false),
    }
}

pub(crate) fn validate_policies(policies: &[Policy]) -> Result<(), ProxyError> {
    for policy in policies {
        if policy.domain.trim().is_empty() {
            return Err(ProxyError::config("policy domain must be non-empty"));
        }
    }
    Ok(())
}

pub(crate) fn resolve_policies(
    config: &SpiderProxyConfig,
    policies_file: Option<&PoliciesFileRaw>,
    override_policies: Option<Vec<Policy>>,
) -> Result<(PolicyDefaults, Vec<Policy>), ProxyError> {
    let policy_defaults = resolve_policy_defaults(config, policies_file);
    if let Some(policies) = override_policies {
        validate_policies(&policies)?;
        return Ok((policy_defaults, policies));
    }
    let Some(file) = policies_file else {
        return Ok((policy_defaults, Vec::new()));
    };
    let mut policies = Vec::with_capacity(file.policies.len());
    for entry in &file.policies {
        policies.push(Policy {
            domain: entry.domain.clone(),
            match_kind: entry.match_kind.unwrap_or(MatchKind::Suffix),
            strategy: entry.strategy.unwrap_or(policy_defaults.strategy),
            timeout_ms: entry.timeout_ms.unwrap_or(policy_defaults.timeout_ms),
            max_retries: entry.max_retries.unwrap_or(policy_defaults.max_retries),
            affinity: entry.affinity.unwrap_or(policy_defaults.affinity),
            preferred_regions: entry.preferred_regions.clone().unwrap_or_default(),
        });
    }
    validate_policies(&policies)?;
    Ok((policy_defaults, policies))
}

/// Load and normalise a main config file plus its referenced nodes/policies.
pub fn load_config_file(path: impl AsRef<Path>) -> Result<ResolvedConfig, ProxyError> {
    let path = path.as_ref();
    let parts = load_config_parts_file(path)?;
    validate_config(&parts.config)?;
    let (policy_defaults, policies) =
        resolve_policies(&parts.config, parts.policies_file.as_ref(), None)?;
    Ok(ResolvedConfig {
        config: parts.config,
        nodes: parts.nodes,
        policy_defaults,
        policies,
        policy_version: parts.policy_version,
    })
}

/// Normalise a main YAML config string, resolving relative nodes/policies files
/// against `base_dir`.
pub fn load_config_from_str(yaml: &str, base_dir: &Path) -> Result<ResolvedConfig, ProxyError> {
    let parts = load_config_parts_str(yaml, base_dir)?;
    validate_config(&parts.config)?;
    let (policy_defaults, policies) =
        resolve_policies(&parts.config, parts.policies_file.as_ref(), None)?;
    Ok(ResolvedConfig {
        config: parts.config,
        nodes: parts.nodes,
        policy_defaults,
        policies,
        policy_version: parts.policy_version,
    })
}
