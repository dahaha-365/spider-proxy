// Package spiderproxy implements the Spider Proxy Protocol V1 SDK for Go.
//
// The SDK keeps the gateway stateless and performs node scheduling, health
// tracking, retry decisions and request signing locally. It never bypasses the
// proxy to reach a target directly: when no healthy node is available a
// *ProxyError with code NO_HEALTHY_NODES (errors.Is(err, ErrNoHealthyNodes)) is
// returned.
package spiderproxy

import "net/http"

// Strategy selects how a node is chosen from the eligible candidate set.
type Strategy string

const (
	// StrategyAuto scores nodes with the unified score formula.
	StrategyAuto Strategy = "auto"
	// StrategyRoundRobin rotates through candidates using a cursor.
	StrategyRoundRobin Strategy = "round_robin"
	// StrategyRandom picks a candidate uniformly using the injected RNG.
	StrategyRandom Strategy = "random"
	// StrategyWeightedRandom picks a candidate proportionally to its weight.
	StrategyWeightedRandom Strategy = "weighted_random"
	// StrategyLowestLatency picks the sampled candidate with the lowest EWMA latency.
	StrategyLowestLatency Strategy = "lowest_latency"
	// StrategyHighestSuccessRate picks the sampled candidate with the highest window success rate.
	StrategyHighestSuccessRate Strategy = "highest_success_rate"
)

// Strategies lists every supported scheduling strategy in canonical order.
var Strategies = []Strategy{
	StrategyAuto,
	StrategyRoundRobin,
	StrategyRandom,
	StrategyWeightedRandom,
	StrategyLowestLatency,
	StrategyHighestSuccessRate,
}

// IsStrategy reports whether s is one of the supported scheduling strategies.
func IsStrategy(s Strategy) bool {
	for _, candidate := range Strategies {
		if candidate == s {
			return true
		}
	}
	return false
}

// NodeState is the health state of a proxy node.
type NodeState string

const (
	StateHealthy  NodeState = "healthy"
	StateDegraded NodeState = "degraded"
	StateOpen     NodeState = "open"
	StateHalfOpen NodeState = "half_open"
	StateDisabled NodeState = "disabled"
)

// SupportedMethods lists the HTTP methods accepted by the Protocol V1 gateway.
var SupportedMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// IsSupportedMethod reports whether method (case-insensitive) is supported.
func IsSupportedMethod(method string) bool {
	upper := upperASCII(method)
	for _, candidate := range SupportedMethods {
		if candidate == upper {
			return true
		}
	}
	return false
}

// ProxyNode describes a configured gateway node.
//
// Region is nil when unset (serialised as JSON null). Inline nodes supplied via
// Options.Nodes use the struct values as-is: build them with NewProxyNode or
// set Enabled and Weight explicitly. Nodes loaded from YAML receive the
// defaults enabled=true, weight=100, region=null.
type ProxyNode struct {
	ID       string  `json:"id" yaml:"id"`
	Region   *string `json:"region" yaml:"region"`
	Endpoint string  `json:"endpoint" yaml:"endpoint"`
	Enabled  bool    `json:"enabled" yaml:"enabled"`
	Weight   float64 `json:"weight" yaml:"weight"`
}

// NodeConfig is an alias for ProxyNode.
type NodeConfig = ProxyNode

// NewProxyNode returns a node with the default enabled=true and weight=100.
func NewProxyNode(id, endpoint string) ProxyNode {
	return ProxyNode{ID: id, Endpoint: endpoint, Enabled: true, Weight: 100}
}

// NodeHealth is an immutable snapshot of a node's health metrics.
type NodeHealth struct {
	NodeID               string    `json:"nodeId"`
	Requests             int       `json:"requests"`
	Successes            int       `json:"successes"`
	Failures             int       `json:"failures"`
	LatencyEwmaMs        float64   `json:"latencyEwmaMs"`
	SuccessRate          float64   `json:"successRate"`
	ConsecutiveFailures  int       `json:"consecutiveFailures"`
	ConsecutiveSuccesses int       `json:"consecutiveSuccesses"`
	State                NodeState `json:"state"`
	CooldownUntil        *int64    `json:"cooldownUntil"`
	LastSuccessAt        *int64    `json:"lastSuccessAt"`
	LastFailureAt        *int64    `json:"lastFailureAt"`
}

// ProxyStats holds cumulative client counters.
type ProxyStats struct {
	Requests      int64 `json:"requests"`
	Successes     int64 `json:"successes"`
	Failures      int64 `json:"failures"`
	Retries       int64 `json:"retries"`
	Attempts      int64 `json:"attempts"`
	GatewayErrors int64 `json:"gatewayErrors"`
	TargetErrors  int64 `json:"targetErrors"`
}

// ProxyResponse is a target response relayed by the gateway. It is only
// returned for responses that do not carry the X-SP-Error-Code header.
type ProxyResponse struct {
	StatusCode     int         `json:"statusCode"`
	Status         int         `json:"status"`
	Headers        http.Header `json:"headers"`
	Body           []byte      `json:"body"`
	URL            string      `json:"url"`
	RequestID      string      `json:"requestId"`
	GatewayVersion string      `json:"gatewayVersion"`
	NodeID         string      `json:"nodeId"`
	ElapsedMs      int64       `json:"elapsedMs"`
}
