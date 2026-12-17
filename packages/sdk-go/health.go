package spiderproxy

import "math"

// NodeMetricsInit is an optional initial-metrics document for constructing a
// node runtime with pre-existing observations (used by scheduler test vectors
// and for restoring snapshots). All fields are optional.
type NodeMetricsInit struct {
	Requests             *int       `json:"requests"`
	Successes            *int       `json:"successes"`
	Failures             *int       `json:"failures"`
	LatencyEwmaMs        *float64   `json:"latencyEwmaMs"`
	SuccessRate          *float64   `json:"successRate"`
	ConsecutiveFailures  *int       `json:"consecutiveFailures"`
	ConsecutiveSuccesses *int       `json:"consecutiveSuccesses"`
	State                *NodeState `json:"state"`
	CooldownUntil        *int64     `json:"cooldownUntil"`
	LastSuccessAt        *int64     `json:"lastSuccessAt"`
	LastFailureAt        *int64     `json:"lastFailureAt"`
	Window               []bool     `json:"window"`
	Samples              []bool     `json:"samples"`
}

// NodeInit describes a node and optional initial state used to build a
// Scheduler or NodeRuntime.
type NodeInit struct {
	ID            string     `json:"id"`
	Region        *string    `json:"region"`
	Endpoint      string     `json:"endpoint"`
	Enabled       *bool      `json:"enabled"`
	Weight        *float64   `json:"weight"`
	State         *NodeState `json:"state"`
	CooldownUntil *int64     `json:"cooldownUntil"`
	LastSuccessAt *int64     `json:"lastSuccessAt"`
	LastFailureAt *int64     `json:"lastFailureAt"`
	// Flat metric conveniences merged below Metrics when provided.
	Requests             *int             `json:"requests"`
	Successes            *int             `json:"successes"`
	Failures             *int             `json:"failures"`
	LatencyEwmaMs        *float64         `json:"latencyEwmaMs"`
	SuccessRate          *float64         `json:"successRate"`
	ConsecutiveFailures  *int             `json:"consecutiveFailures"`
	ConsecutiveSuccesses *int             `json:"consecutiveSuccesses"`
	Metrics              *NodeMetricsInit `json:"metrics"`
	// Now is only used by test vectors to drive per-node refresh; it is ignored
	// when constructing the runtime.
	Now *int64 `json:"now"`
}

func firstInt(values ...*int) *int {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func firstFloat(values ...*float64) *float64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func firstInt64(values ...*int64) *int64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func firstState(values ...*NodeState) *NodeState {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func derefInt(value *int, fallback int) int {
	if value == nil {
		return fallback
	}
	return *value
}

func derefFloat(value *float64, fallback float64) float64 {
	if value == nil {
		return fallback
	}
	return *value
}

func copyInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	v := *value
	return &v
}

func clamp01(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

// NodeRuntime is the mutable health state and metric tracker for one node.
// It is not safe for concurrent use; SpiderProxy serialises access internally.
type NodeRuntime struct {
	ID       string
	Region   *string
	Endpoint string
	Enabled  bool
	Weight   float64
	Config   *SchedulerConfig

	Requests             int
	Successes            int
	Failures             int
	LatencyEwmaMs        float64
	ConsecutiveFailures  int
	ConsecutiveSuccesses int
	State                NodeState
	CooldownUntil        *int64
	LastSuccessAt        *int64
	LastFailureAt        *int64
	Window               []bool
}

// NewNodeRuntime builds a node runtime from init, applying node config defaults
// (enabled=true, weight=100, region=null) and reconstructing the rolling window
// from initial metrics when needed.
func NewNodeRuntime(init NodeInit, config *SchedulerConfig) *NodeRuntime {
	if config == nil {
		defaults := DefaultSchedulerConfig()
		config = &defaults
	}
	node := &NodeRuntime{
		ID:       init.ID,
		Region:   init.Region,
		Endpoint: init.Endpoint,
		Config:   config,
	}
	if init.Enabled != nil {
		node.Enabled = *init.Enabled
	} else {
		node.Enabled = true
	}
	if init.Weight != nil {
		node.Weight = *init.Weight
	} else {
		node.Weight = 100
	}

	metrics := NodeMetricsInit{}
	if init.Metrics != nil {
		metrics = *init.Metrics
	}
	requests := derefInt(firstInt(metrics.Requests, init.Requests), 0)
	successes := derefInt(firstInt(metrics.Successes, init.Successes), 0)
	failuresPtr := firstInt(metrics.Failures, init.Failures)
	failures := 0
	if failuresPtr != nil {
		failures = *failuresPtr
	} else if requests > 0 {
		failures = requests - successes
		if failures < 0 {
			failures = 0
		}
	}
	successRate := firstFloat(metrics.SuccessRate, init.SuccessRate)
	node.Requests = requests
	node.Successes = successes
	node.Failures = failures
	node.LatencyEwmaMs = derefFloat(firstFloat(metrics.LatencyEwmaMs, init.LatencyEwmaMs), 0)
	node.ConsecutiveFailures = derefInt(firstInt(metrics.ConsecutiveFailures, init.ConsecutiveFailures), 0)
	node.ConsecutiveSuccesses = derefInt(firstInt(metrics.ConsecutiveSuccesses, init.ConsecutiveSuccesses), 0)
	node.CooldownUntil = copyInt64(firstInt64(metrics.CooldownUntil, init.CooldownUntil))
	node.LastSuccessAt = copyInt64(firstInt64(metrics.LastSuccessAt, init.LastSuccessAt))
	node.LastFailureAt = copyInt64(firstInt64(metrics.LastFailureAt, init.LastFailureAt))

	if state := firstState(metrics.State, init.State); state != nil {
		node.State = *state
	} else if node.Enabled {
		node.State = StateHealthy
	} else {
		node.State = StateDisabled
	}

	providedWindow := metrics.Window
	if providedWindow == nil {
		providedWindow = metrics.Samples
	}
	if providedWindow != nil {
		window := make([]bool, len(providedWindow))
		copy(window, providedWindow)
		node.Window = window
	} else if requests > 0 || successes > 0 || failures > 0 {
		limit := config.SampleWindow
		if limit < 1 {
			limit = 1
		}
		length := requests
		if length > limit {
			length = limit
		}
		successCount := successes
		if successCount < 0 {
			successCount = 0
		}
		if successCount > length {
			successCount = length
		}
		if successRate != nil && requests > config.SampleWindow {
			successCount = int(math.Round(clamp01(*successRate) * float64(length)))
		}
		window := make([]bool, length)
		for i := 0; i < length; i++ {
			window[i] = i < successCount
		}
		node.Window = window
	} else {
		node.Window = []bool{}
	}
	return node
}

func (n *NodeRuntime) schedulerConfig() SchedulerConfig {
	if n.Config != nil {
		return *n.Config
	}
	return DefaultSchedulerConfig()
}

// SuccessRate is the success ratio over the rolling window, or 0 when the
// window is empty.
func (n *NodeRuntime) SuccessRate() float64 {
	if len(n.Window) == 0 {
		return 0
	}
	count := 0
	for _, outcome := range n.Window {
		if outcome {
			count++
		}
	}
	return float64(count) / float64(len(n.Window))
}

// EnoughSamples reports whether the node has at least minSamples requests.
func (n *NodeRuntime) EnoughSamples() bool {
	return n.Requests >= n.schedulerConfig().MinSamples
}

func (n *NodeRuntime) pushOutcome(outcome bool) {
	n.Window = append(n.Window, outcome)
	limit := n.schedulerConfig().SampleWindow
	if limit < 1 {
		limit = 1
	}
	if len(n.Window) > limit {
		trimmed := make([]bool, limit)
		copy(trimmed, n.Window[len(n.Window)-limit:])
		n.Window = trimmed
	}
}

// RecordSuccess records a successful attempt with its latency and records the
// health state transition per health-state.md.
func (n *NodeRuntime) RecordSuccess(latencyMs float64, now int64) {
	cfg := n.schedulerConfig()
	n.pushOutcome(true)
	n.Requests++
	n.Successes++
	n.ConsecutiveFailures = 0
	n.ConsecutiveSuccesses++
	if n.Requests == 1 {
		n.LatencyEwmaMs = latencyMs
	} else {
		n.LatencyEwmaMs = (1-cfg.LatencyAlpha)*n.LatencyEwmaMs + cfg.LatencyAlpha*latencyMs
	}
	at := now
	n.LastSuccessAt = &at

	switch n.State {
	case StateHalfOpen:
		n.State = StateHealthy
		n.CooldownUntil = nil
	case StateDegraded:
		if len(n.Window) >= cfg.MinSamples &&
			n.SuccessRate() >= cfg.FailureThreshold &&
			n.ConsecutiveSuccesses >= cfg.RecoverySuccesses {
			n.State = StateHealthy
		}
	}
}

// RecordFailure records a failed attempt and applies the health state
// transitions per health-state.md.
func (n *NodeRuntime) RecordFailure(now int64) {
	cfg := n.schedulerConfig()
	n.pushOutcome(false)
	n.Requests++
	n.Failures++
	n.ConsecutiveFailures++
	n.ConsecutiveSuccesses = 0
	at := now
	n.LastFailureAt = &at

	if n.State == StateHalfOpen {
		n.State = StateOpen
		cooldown := now + int64(cfg.CooldownMs)
		n.CooldownUntil = &cooldown
		return
	}
	if n.State == StateHealthy || n.State == StateDegraded {
		rate := n.SuccessRate()
		if n.ConsecutiveFailures >= cfg.OpenAfterConsecutiveFailures ||
			(len(n.Window) >= cfg.MinSamples && rate < cfg.FailureThreshold/2) {
			n.State = StateOpen
			cooldown := now + int64(cfg.CooldownMs)
			n.CooldownUntil = &cooldown
		} else if n.State == StateHealthy && len(n.Window) >= cfg.MinSamples && rate < cfg.FailureThreshold {
			n.State = StateDegraded
		}
	}
}

// Refresh applies the open -> half_open cooldown transition when now has
// reached cooldownUntil.
func (n *NodeRuntime) Refresh(now int64) {
	if n.State == StateOpen && n.CooldownUntil != nil && now >= *n.CooldownUntil {
		n.State = StateHalfOpen
	}
}

// Disable marks the node disabled and clears any cooldown.
func (n *NodeRuntime) Disable(now int64) {
	_ = now
	n.State = StateDisabled
	n.CooldownUntil = nil
}

// Score computes the unified node score using this node's scheduler config.
func (n *NodeRuntime) Score() float64 {
	return n.ScoreWith(n.schedulerConfig())
}

// ScoreWith computes the unified node score using config.
func (n *NodeRuntime) ScoreWith(cfg SchedulerConfig) float64 {
	s := (float64(n.Successes) + cfg.BetaAlpha) / (float64(n.Requests) + cfg.BetaAlpha + cfg.BetaBeta)
	latency := n.LatencyEwmaMs
	if latency <= 0 {
		latency = cfg.TargetLatencyMs
	}
	l := math.Exp(-latency / cfg.TargetLatencyMs)
	r := math.Min(1, float64(n.ConsecutiveSuccesses)/float64(cfg.RecoverySuccesses))
	w := math.Min(100, math.Max(0, n.Weight)) / 100
	return 0.45*s + 0.30*l + 0.15*r + 0.10*w
}

// Snapshot returns an immutable copy of the node's health metrics.
func (n *NodeRuntime) Snapshot() NodeHealth {
	return NodeHealth{
		NodeID:               n.ID,
		Requests:             n.Requests,
		Successes:            n.Successes,
		Failures:             n.Failures,
		LatencyEwmaMs:        n.LatencyEwmaMs,
		SuccessRate:          n.SuccessRate(),
		ConsecutiveFailures:  n.ConsecutiveFailures,
		ConsecutiveSuccesses: n.ConsecutiveSuccesses,
		State:                n.State,
		CooldownUntil:        copyInt64(n.CooldownUntil),
		LastSuccessAt:        copyInt64(n.LastSuccessAt),
		LastFailureAt:        copyInt64(n.LastFailureAt),
	}
}

// ToNode returns the static node configuration.
func (n *NodeRuntime) ToNode() ProxyNode {
	var region *string
	if n.Region != nil {
		r := *n.Region
		region = &r
	}
	return ProxyNode{
		ID:       n.ID,
		Region:   region,
		Endpoint: n.Endpoint,
		Enabled:  n.Enabled,
		Weight:   n.Weight,
	}
}
