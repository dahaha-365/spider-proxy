//! Shared data models.

use serde::{Deserialize, Serialize, Serializer};

pub const SUPPORTED_METHODS: [&str; 7] =
    ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"];

fn default_true() -> bool {
    true
}

fn default_weight() -> f64 {
    100.0
}

fn serialize_weight<S>(weight: &f64, serializer: S) -> Result<S::Ok, S::Error>
where
    S: Serializer,
{
    if weight.is_finite()
        && weight.fract() == 0.0
        && *weight >= i64::MIN as f64
        && *weight <= i64::MAX as f64
    {
        serializer.serialize_i64(*weight as i64)
    } else {
        serializer.serialize_f64(*weight)
    }
}

/// A gateway node from `nodes.yaml` or provided programmatically.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct ProxyNode {
    pub id: String,
    #[serde(default)]
    pub region: Option<String>,
    pub endpoint: String,
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default = "default_weight", serialize_with = "serialize_weight")]
    pub weight: f64,
}

impl ProxyNode {
    /// Convenience constructor with protocol defaults (`enabled: true`,
    /// `weight: 100`, no region).
    pub fn new(id: impl Into<String>, endpoint: impl Into<String>) -> Self {
        ProxyNode {
            id: id.into(),
            region: None,
            endpoint: endpoint.into(),
            enabled: true,
            weight: 100.0,
        }
    }
}

/// Check whether a method string is one of the protocol-supported methods.
pub fn is_supported_method(method: &str) -> bool {
    SUPPORTED_METHODS
        .iter()
        .any(|allowed| allowed.eq_ignore_ascii_case(method.trim()))
}
