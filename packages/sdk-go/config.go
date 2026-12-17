package spiderproxy

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ConcurrencyConfig holds the client concurrency limits. v1 SDKs parse and
// expose these values for parity; they are not enforced by this SDK.
type ConcurrencyConfig struct {
	MaxGlobal  int `json:"maxGlobal" yaml:"maxGlobal"`
	MaxPerNode int `json:"maxPerNode" yaml:"maxPerNode"`
}

// ClientConfig holds the normalised client settings.
type ClientConfig struct {
	TimeoutMs   int               `json:"timeoutMs" yaml:"timeoutMs"`
	MaxRetries  int               `json:"maxRetries" yaml:"maxRetries"`
	Strict      bool              `json:"strict" yaml:"strict"`
	Strategy    Strategy          `json:"strategy" yaml:"strategy"`
	Concurrency ConcurrencyConfig `json:"concurrency" yaml:"concurrency"`
}

// AuthConfig holds the normalised authentication settings. Secret is nil
// unless a literal secret was present in the configuration; environment
// resolution is kept separately in ResolvedConfig.ResolvedSecret.
type AuthConfig struct {
	KeyID     string  `json:"keyId" yaml:"keyId"`
	SecretEnv string  `json:"secretEnv" yaml:"secretEnv"`
	Secret    *string `json:"secret" yaml:"secret"`
}

// SchedulerConfig holds scheduler and health scoring settings.
type SchedulerConfig struct {
	MinSamples                   int     `json:"minSamples" yaml:"minSamples"`
	SampleWindow                 int     `json:"sampleWindow" yaml:"sampleWindow"`
	FailureThreshold             float64 `json:"failureThreshold" yaml:"failureThreshold"`
	CooldownMs                   int     `json:"cooldownMs" yaml:"cooldownMs"`
	RecoverySuccesses            int     `json:"recoverySuccesses" yaml:"recoverySuccesses"`
	TargetLatencyMs              float64 `json:"targetLatencyMs" yaml:"targetLatencyMs"`
	LatencyAlpha                 float64 `json:"latencyAlpha" yaml:"latencyAlpha"`
	BetaAlpha                    float64 `json:"betaAlpha" yaml:"betaAlpha"`
	BetaBeta                     float64 `json:"betaBeta" yaml:"betaBeta"`
	OpenAfterConsecutiveFailures int     `json:"openAfterConsecutiveFailures" yaml:"openAfterConsecutiveFailures"`
}

// DefaultSchedulerConfig returns the protocol scheduler defaults.
func DefaultSchedulerConfig() SchedulerConfig {
	return SchedulerConfig{
		MinSamples:                   5,
		SampleWindow:                 100,
		FailureThreshold:             0.5,
		CooldownMs:                   30000,
		RecoverySuccesses:            3,
		TargetLatencyMs:              1000,
		LatencyAlpha:                 0.2,
		BetaAlpha:                    1,
		BetaBeta:                     1,
		OpenAfterConsecutiveFailures: 3,
	}
}

// HealthConfig holds passive health tracking settings.
type HealthConfig struct {
	ActiveProbe     bool `json:"activeProbe" yaml:"activeProbe"`
	PassiveTracking bool `json:"passiveTracking" yaml:"passiveTracking"`
}

// RetryConfig holds retry decision settings.
type RetryConfig struct {
	RetryableMethods  []string `json:"retryableMethods" yaml:"retryableMethods"`
	RetryableStatuses []int    `json:"retryableStatuses" yaml:"retryableStatuses"`
	MaxAttempts       int      `json:"maxAttempts" yaml:"maxAttempts"`
	BackoffBaseMs     int      `json:"backoffBaseMs" yaml:"backoffBaseMs"`
	BackoffMaxMs      int      `json:"backoffMaxMs" yaml:"backoffMaxMs"`
	Jitter            bool     `json:"jitter" yaml:"jitter"`
}

// DefaultRetryConfig returns the protocol retry defaults.
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		RetryableMethods:  []string{"GET", "HEAD", "OPTIONS"},
		RetryableStatuses: []int{408, 425, 429, 500, 502, 503, 504},
		MaxAttempts:       3,
		BackoffBaseMs:     200,
		BackoffMaxMs:      3000,
		Jitter:            true,
	}
}

// LoggingConfig holds logging settings.
type LoggingConfig struct {
	Level            string `json:"level" yaml:"level"`
	RequestMetrics   bool   `json:"requestMetrics" yaml:"requestMetrics"`
	SensitiveHeaders bool   `json:"sensitiveHeaders" yaml:"sensitiveHeaders"`
}

// NormalizedConfig is the normalised configuration document.
type NormalizedConfig struct {
	Version      int             `json:"version" yaml:"version"`
	Client       ClientConfig    `json:"client" yaml:"client"`
	Auth         AuthConfig      `json:"auth" yaml:"auth"`
	NodesFile    *string         `json:"nodesFile" yaml:"nodesFile"`
	PoliciesFile *string         `json:"policiesFile" yaml:"policiesFile"`
	Scheduler    SchedulerConfig `json:"scheduler" yaml:"scheduler"`
	Health       HealthConfig    `json:"health" yaml:"health"`
	Retry        RetryConfig     `json:"retry" yaml:"retry"`
	Logging      LoggingConfig   `json:"logging" yaml:"logging"`
}

// PolicyDefaults are the resolved policy defaults.
type PolicyDefaults struct {
	Strategy   Strategy `json:"strategy" yaml:"strategy"`
	TimeoutMs  int      `json:"timeoutMs" yaml:"timeoutMs"`
	MaxRetries int      `json:"maxRetries" yaml:"maxRetries"`
	Affinity   bool     `json:"affinity" yaml:"affinity"`
}

// Policy is a fully resolved domain policy.
type Policy struct {
	Domain           string   `json:"domain" yaml:"domain"`
	Match            string   `json:"match" yaml:"match"`
	Strategy         Strategy `json:"strategy" yaml:"strategy"`
	TimeoutMs        int      `json:"timeoutMs" yaml:"timeoutMs"`
	MaxRetries       int      `json:"maxRetries" yaml:"maxRetries"`
	Affinity         bool     `json:"affinity" yaml:"affinity"`
	PreferredRegions []string `json:"preferredRegions" yaml:"preferredRegions"`
}

// PolicyDefaultsInput is the raw optional defaults block of a policies file.
type PolicyDefaultsInput struct {
	Strategy   Strategy `json:"strategy,omitempty" yaml:"strategy,omitempty"`
	TimeoutMs  *int     `json:"timeoutMs,omitempty" yaml:"timeoutMs,omitempty"`
	MaxRetries *int     `json:"maxRetries,omitempty" yaml:"maxRetries,omitempty"`
	Affinity   *bool    `json:"affinity,omitempty" yaml:"affinity,omitempty"`
}

// PolicyEntry is a raw domain policy entry as written in a policies file.
type PolicyEntry struct {
	Domain           string   `json:"domain" yaml:"domain"`
	Match            string   `json:"match,omitempty" yaml:"match,omitempty"`
	Strategy         Strategy `json:"strategy,omitempty" yaml:"strategy,omitempty"`
	TimeoutMs        *int     `json:"timeoutMs,omitempty" yaml:"timeoutMs,omitempty"`
	MaxRetries       *int     `json:"maxRetries,omitempty" yaml:"maxRetries,omitempty"`
	Affinity         *bool    `json:"affinity,omitempty" yaml:"affinity,omitempty"`
	PreferredRegions []string `json:"preferredRegions,omitempty" yaml:"preferredRegions,omitempty"`
}

// PoliciesConfig is the raw policies file structure accepted by Options.Policies.
type PoliciesConfig struct {
	Version  int                  `json:"version" yaml:"version"`
	Defaults *PolicyDefaultsInput `json:"defaults,omitempty" yaml:"defaults,omitempty"`
	Policies []PolicyEntry        `json:"policies" yaml:"policies"`
}

// ResolvedConfig is the normalised configuration bundle: the config document,
// nodes, resolved policy defaults and resolved policies. It marshals to the
// same JSON structure as tests/fixtures/config/expected.json. ResolvedSecret
// holds the environment-resolved secret and is never serialised.
type ResolvedConfig struct {
	Config         NormalizedConfig `json:"config"`
	Nodes          []ProxyNode      `json:"nodes"`
	PolicyDefaults PolicyDefaults   `json:"policyDefaults"`
	Policies       []Policy         `json:"policies"`
	ResolvedSecret string           `json:"-"`
}

// ToContractMap returns the contract JSON structure as a generic map.
func (r *ResolvedConfig) ToContractMap() (map[string]any, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// EffectiveSecret returns the resolved authentication secret for this config.
func (r *ResolvedConfig) EffectiveSecret() string {
	if r.ResolvedSecret != "" {
		return r.ResolvedSecret
	}
	return resolveSecret(r.Config, "", nil)
}

type numberRange struct {
	hasMin       bool
	min          float64
	minExclusive bool
	hasMax       bool
	max          float64
}

func minOnly(min float64) numberRange {
	return numberRange{hasMin: true, min: min}
}

func minMaxRange(min, max float64) numberRange {
	return numberRange{hasMin: true, min: min, hasMax: true, max: max}
}

func exclusiveMinMax(minExclusive, max float64) numberRange {
	return numberRange{hasMin: true, min: minExclusive, minExclusive: true, hasMax: true, max: max}
}

func exclusiveMinOnly(minExclusive float64) numberRange {
	return numberRange{hasMin: true, min: minExclusive, minExclusive: true}
}

func formatNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func validateNumber(f float64, name string, r numberRange, integer bool) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return configErrorf("%s must be a finite number", name)
	}
	if integer && f != math.Trunc(f) {
		return configErrorf("%s must be an integer", name)
	}
	if r.hasMin {
		if r.minExclusive {
			if f <= r.min {
				return configErrorf("%s must be > %s", name, formatNumber(r.min))
			}
		} else if f < r.min {
			return configErrorf("%s must be >= %s", name, formatNumber(r.min))
		}
	}
	if r.hasMax && f > r.max {
		return configErrorf("%s must be <= %s", name, formatNumber(r.max))
	}
	return nil
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func toMapValue(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			key, ok := k.(string)
			if !ok {
				return nil, false
			}
			out[key] = val
		}
		return out, true
	default:
		return nil, false
	}
}

func present(m map[string]any, key string) (any, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, false
	}
	return v, true
}

func readObject(m map[string]any, key, name string) (map[string]any, error) {
	v, ok := present(m, key)
	if !ok {
		return map[string]any{}, nil
	}
	obj, ok := toMapValue(v)
	if !ok {
		return nil, configErrorf("%s must be an object", name)
	}
	return obj, nil
}

func readNumber(m map[string]any, key string, fallback float64, name string, r numberRange) (float64, error) {
	v, ok := present(m, key)
	if !ok {
		return fallback, nil
	}
	f, ok := numberValue(v)
	if !ok {
		return 0, configErrorf("%s must be a finite number", name)
	}
	if err := validateNumber(f, name, r, false); err != nil {
		return 0, err
	}
	return f, nil
}

func readInt(m map[string]any, key string, fallback int, name string, r numberRange) (int, error) {
	v, ok := present(m, key)
	if !ok {
		return fallback, nil
	}
	f, ok := numberValue(v)
	if !ok {
		return 0, configErrorf("%s must be a finite number", name)
	}
	if err := validateNumber(f, name, r, true); err != nil {
		return 0, err
	}
	return int(f), nil
}

func readBool(m map[string]any, key string, fallback bool, name string) (bool, error) {
	v, ok := present(m, key)
	if !ok {
		return fallback, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, configErrorf("%s must be a boolean", name)
	}
	return b, nil
}

func readString(m map[string]any, key string, fallback string, name string) (string, error) {
	v, ok := present(m, key)
	if !ok {
		return fallback, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", configErrorf("%s must be a string", name)
	}
	return s, nil
}

func readOptionalString(m map[string]any, key, name string) (*string, error) {
	v, ok := present(m, key)
	if !ok {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, configErrorf("%s must be a string", name)
	}
	return &s, nil
}

func asAnySlice(v any) ([]any, bool) {
	switch list := v.(type) {
	case []any:
		return list, true
	case []string:
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = item
		}
		return out, true
	case []int:
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = item
		}
		return out, true
	case []float64:
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = item
		}
		return out, true
	default:
		return nil, false
	}
}

func readStringSlice(m map[string]any, key string, fallback []string, name string) ([]string, error) {
	v, ok := present(m, key)
	if !ok {
		out := make([]string, len(fallback))
		copy(out, fallback)
		return out, nil
	}
	list, ok := asAnySlice(v)
	if !ok {
		return nil, configErrorf("%s must be an array", name)
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, configErrorf("%s must contain only strings", name)
		}
		out = append(out, s)
	}
	return out, nil
}

func readIntSlice(m map[string]any, key string, fallback []int, name string) ([]int, error) {
	v, ok := present(m, key)
	if !ok {
		out := make([]int, len(fallback))
		copy(out, fallback)
		return out, nil
	}
	list, ok := asAnySlice(v)
	if !ok {
		return nil, configErrorf("%s must be an array", name)
	}
	out := make([]int, 0, len(list))
	for _, item := range list {
		f, ok := numberValue(item)
		if !ok || f != math.Trunc(f) {
			return nil, configErrorf("%s must contain only integers", name)
		}
		out = append(out, int(f))
	}
	return out, nil
}

func readStrategy(m map[string]any, key string, fallback Strategy, name string) (Strategy, error) {
	v, ok := present(m, key)
	if !ok {
		return fallback, nil
	}
	s, ok := v.(string)
	if !ok || !IsStrategy(Strategy(s)) {
		return "", configErrorf("%s must be one of: auto, round_robin, random, weighted_random, lowest_latency, highest_success_rate", name)
	}
	return Strategy(s), nil
}

func rejectUnknownKeys(m map[string]any, allowed []string, context string) error {
	for key := range m {
		if !containsString(allowed, key) {
			return configErrorf("unknown field %q in %s", key, context)
		}
	}
	return nil
}

func parseVersionOne(m map[string]any, name string) error {
	v, ok := present(m, "version")
	if !ok {
		return configErrorf("%s version must be 1", name)
	}
	f, ok := numberValue(v)
	if !ok || f != 1 {
		return configErrorf("%s version must be 1", name)
	}
	return nil
}

// NormalizeNodes validates and normalises a nodes document.
func NormalizeNodes(rawNodes any) ([]ProxyNode, error) {
	if rawNodes == nil {
		return []ProxyNode{}, nil
	}
	root, ok := toMapValue(rawNodes)
	if !ok {
		return nil, configErrorf("nodes configuration must be an object")
	}
	if err := rejectUnknownKeys(root, []string{"version", "nodes"}, "nodes configuration"); err != nil {
		return nil, err
	}
	if err := parseVersionOne(root, "nodes configuration"); err != nil {
		return nil, err
	}
	listValue, ok := present(root, "nodes")
	if !ok {
		return nil, configErrorf("nodes configuration must contain a nodes array")
	}
	list, ok := asAnySlice(listValue)
	if !ok {
		return nil, configErrorf("nodes configuration must contain a nodes array")
	}
	seen := make(map[string]struct{}, len(list))
	nodes := make([]ProxyNode, 0, len(list))
	for index, item := range list {
		name := "nodes[" + strconv.Itoa(index) + "]"
		entry, ok := toMapValue(item)
		if !ok {
			return nil, configErrorf("%s must be an object", name)
		}
		if err := rejectUnknownKeys(entry, []string{"id", "region", "endpoint", "enabled", "weight"}, name); err != nil {
			return nil, err
		}
		idValue, _ := present(entry, "id")
		id, ok := idValue.(string)
		if !ok || id == "" {
			return nil, configErrorf("%s.id must be a non-empty string", name)
		}
		if _, dup := seen[id]; dup {
			return nil, configErrorf("Duplicate node id: %s", id)
		}
		seen[id] = struct{}{}
		endpointValue, _ := present(entry, "endpoint")
		endpoint, ok := endpointValue.(string)
		if !ok || !isHTTPEndpoint(endpoint) {
			return nil, configErrorf("%s.endpoint must be an http(s) URL", name)
		}
		region, err := readOptionalString(entry, "region", name+".region")
		if err != nil {
			return nil, err
		}
		enabled, err := readBool(entry, "enabled", true, name+".enabled")
		if err != nil {
			return nil, err
		}
		weight, err := readNumber(entry, "weight", 100, name+".weight", minMaxRange(0, 1000))
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, ProxyNode{
			ID:       id,
			Region:   region,
			Endpoint: endpoint,
			Enabled:  enabled,
			Weight:   weight,
		})
	}
	return nodes, nil
}

func isHTTPEndpoint(endpoint string) bool {
	lower := strings.ToLower(endpoint)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// NormalizePolicies validates and normalises a policies document against the
// effective client settings.
func NormalizePolicies(rawPolicies any, client ClientConfig) (PolicyDefaults, []Policy, error) {
	if rawPolicies == nil {
		return PolicyDefaults{
			Strategy:   client.Strategy,
			TimeoutMs:  client.TimeoutMs,
			MaxRetries: client.MaxRetries,
			Affinity:   false,
		}, []Policy{}, nil
	}
	root, ok := toMapValue(rawPolicies)
	if !ok {
		return PolicyDefaults{}, nil, configErrorf("policies configuration must be an object")
	}
	if err := rejectUnknownKeys(root, []string{"version", "defaults", "policies"}, "policies configuration"); err != nil {
		return PolicyDefaults{}, nil, err
	}
	if err := parseVersionOne(root, "policies configuration"); err != nil {
		return PolicyDefaults{}, nil, err
	}
	defaultsRaw, err := readObject(root, "defaults", "policies.defaults")
	if err != nil {
		return PolicyDefaults{}, nil, err
	}
	if err := rejectUnknownKeys(defaultsRaw, []string{"strategy", "timeoutMs", "maxRetries", "affinity"}, "policies.defaults"); err != nil {
		return PolicyDefaults{}, nil, err
	}
	strategy, err := readStrategy(defaultsRaw, "strategy", client.Strategy, "policies.defaults.strategy")
	if err != nil {
		return PolicyDefaults{}, nil, err
	}
	timeoutMs, err := readInt(defaultsRaw, "timeoutMs", client.TimeoutMs, "policies.defaults.timeoutMs", minMaxRange(1000, 24000))
	if err != nil {
		return PolicyDefaults{}, nil, err
	}
	maxRetries, err := readInt(defaultsRaw, "maxRetries", client.MaxRetries, "policies.defaults.maxRetries", minMaxRange(0, 10))
	if err != nil {
		return PolicyDefaults{}, nil, err
	}
	affinity, err := readBool(defaultsRaw, "affinity", false, "policies.defaults.affinity")
	if err != nil {
		return PolicyDefaults{}, nil, err
	}
	policyDefaults := PolicyDefaults{
		Strategy:   strategy,
		TimeoutMs:  timeoutMs,
		MaxRetries: maxRetries,
		Affinity:   affinity,
	}

	rawList := []any{}
	if value, ok := present(root, "policies"); ok {
		list, ok := asAnySlice(value)
		if !ok {
			return PolicyDefaults{}, nil, configErrorf("policies.policies must be an array")
		}
		rawList = list
	}
	policies := make([]Policy, 0, len(rawList))
	for index, item := range rawList {
		name := "policies[" + strconv.Itoa(index) + "]"
		entry, ok := toMapValue(item)
		if !ok {
			return PolicyDefaults{}, nil, configErrorf("%s must be an object", name)
		}
		if err := rejectUnknownKeys(entry, []string{"domain", "match", "strategy", "timeoutMs", "maxRetries", "affinity", "preferredRegions"}, name); err != nil {
			return PolicyDefaults{}, nil, err
		}
		domainValue, _ := present(entry, "domain")
		domain, ok := domainValue.(string)
		if !ok || domain == "" {
			return PolicyDefaults{}, nil, configErrorf("%s.domain must be a non-empty string", name)
		}
		match := "suffix"
		if value, ok := present(entry, "match"); ok {
			text, isString := value.(string)
			if !isString || (text != "exact" && text != "suffix") {
				return PolicyDefaults{}, nil, configErrorf("%s.match must be 'exact' or 'suffix'", name)
			}
			match = text
		}
		entryStrategy, err := readStrategy(entry, "strategy", policyDefaults.Strategy, name+".strategy")
		if err != nil {
			return PolicyDefaults{}, nil, err
		}
		entryTimeout, err := readInt(entry, "timeoutMs", policyDefaults.TimeoutMs, name+".timeoutMs", minMaxRange(1000, 24000))
		if err != nil {
			return PolicyDefaults{}, nil, err
		}
		entryRetries, err := readInt(entry, "maxRetries", policyDefaults.MaxRetries, name+".maxRetries", minMaxRange(0, 10))
		if err != nil {
			return PolicyDefaults{}, nil, err
		}
		entryAffinity, err := readBool(entry, "affinity", policyDefaults.Affinity, name+".affinity")
		if err != nil {
			return PolicyDefaults{}, nil, err
		}
		preferredRegions, err := readStringSlice(entry, "preferredRegions", []string{}, name+".preferredRegions")
		if err != nil {
			return PolicyDefaults{}, nil, err
		}
		policies = append(policies, Policy{
			Domain:           domain,
			Match:            match,
			Strategy:         entryStrategy,
			TimeoutMs:        entryTimeout,
			MaxRetries:       entryRetries,
			Affinity:         entryAffinity,
			PreferredRegions: preferredRegions,
		})
	}
	return policyDefaults, policies, nil
}

// NormalizeConfig validates raw configuration documents (maps as produced by
// YAML/JSON decoding) and returns the resolved configuration bundle.
func NormalizeConfig(rawConfig, rawNodes, rawPolicies any) (*ResolvedConfig, error) {
	root, ok := toMapValue(rawConfig)
	if !ok {
		return nil, configErrorf("Configuration must be an object")
	}
	if err := rejectUnknownKeys(root, []string{"version", "client", "auth", "nodesFile", "policiesFile", "scheduler", "health", "retry", "logging"}, "configuration"); err != nil {
		return nil, err
	}
	if err := parseVersionOne(root, "Configuration"); err != nil {
		return nil, err
	}

	clientRaw, err := readObject(root, "client", "client")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(clientRaw, []string{"timeoutMs", "maxRetries", "strict", "strategy", "concurrency"}, "client"); err != nil {
		return nil, err
	}
	concurrencyRaw, err := readObject(clientRaw, "concurrency", "client.concurrency")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(concurrencyRaw, []string{"maxGlobal", "maxPerNode"}, "client.concurrency"); err != nil {
		return nil, err
	}
	clientTimeout, err := readInt(clientRaw, "timeoutMs", 25000, "client.timeoutMs", minOnly(100))
	if err != nil {
		return nil, err
	}
	clientRetries, err := readInt(clientRaw, "maxRetries", 2, "client.maxRetries", minOnly(0))
	if err != nil {
		return nil, err
	}
	clientStrict, err := readBool(clientRaw, "strict", true, "client.strict")
	if err != nil {
		return nil, err
	}
	clientStrategy, err := readStrategy(clientRaw, "strategy", StrategyAuto, "client.strategy")
	if err != nil {
		return nil, err
	}
	maxGlobal, err := readInt(concurrencyRaw, "maxGlobal", 20, "client.concurrency.maxGlobal", minOnly(1))
	if err != nil {
		return nil, err
	}
	maxPerNode, err := readInt(concurrencyRaw, "maxPerNode", 5, "client.concurrency.maxPerNode", minOnly(1))
	if err != nil {
		return nil, err
	}
	client := ClientConfig{
		TimeoutMs:  clientTimeout,
		MaxRetries: clientRetries,
		Strict:     clientStrict,
		Strategy:   clientStrategy,
		Concurrency: ConcurrencyConfig{
			MaxGlobal:  maxGlobal,
			MaxPerNode: maxPerNode,
		},
	}

	authValue, ok := present(root, "auth")
	if !ok {
		return nil, configErrorf("auth configuration is required")
	}
	authRaw, ok := toMapValue(authValue)
	if !ok {
		return nil, configErrorf("auth configuration is required")
	}
	if err := rejectUnknownKeys(authRaw, []string{"keyId", "secretEnv", "secret"}, "auth"); err != nil {
		return nil, err
	}
	keyIDValue, _ := present(authRaw, "keyId")
	keyID, ok := keyIDValue.(string)
	if !ok || keyID == "" {
		return nil, configErrorf("auth.keyId must be a non-empty string")
	}
	secretEnv, err := readString(authRaw, "secretEnv", "SPIDER_PROXY_SECRET", "auth.secretEnv")
	if err != nil {
		return nil, err
	}
	var secret *string
	if value, ok := present(authRaw, "secret"); ok {
		text, isString := value.(string)
		if !isString {
			return nil, configErrorf("auth.secret must be a string")
		}
		secret = &text
	}

	nodesFile, err := readOptionalString(root, "nodesFile", "nodesFile")
	if err != nil {
		return nil, err
	}
	policiesFile, err := readOptionalString(root, "policiesFile", "policiesFile")
	if err != nil {
		return nil, err
	}

	schedulerRaw, err := readObject(root, "scheduler", "scheduler")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(schedulerRaw, []string{
		"minSamples", "sampleWindow", "failureThreshold", "cooldownMs", "recoverySuccesses",
		"targetLatencyMs", "latencyAlpha", "betaAlpha", "betaBeta", "openAfterConsecutiveFailures",
	}, "scheduler"); err != nil {
		return nil, err
	}
	scheduler := DefaultSchedulerConfig()
	if scheduler.MinSamples, err = readInt(schedulerRaw, "minSamples", scheduler.MinSamples, "scheduler.minSamples", minOnly(1)); err != nil {
		return nil, err
	}
	if scheduler.SampleWindow, err = readInt(schedulerRaw, "sampleWindow", scheduler.SampleWindow, "scheduler.sampleWindow", minOnly(1)); err != nil {
		return nil, err
	}
	if scheduler.FailureThreshold, err = readNumber(schedulerRaw, "failureThreshold", scheduler.FailureThreshold, "scheduler.failureThreshold", minMaxRange(0, 1)); err != nil {
		return nil, err
	}
	if scheduler.CooldownMs, err = readInt(schedulerRaw, "cooldownMs", scheduler.CooldownMs, "scheduler.cooldownMs", minOnly(0)); err != nil {
		return nil, err
	}
	if scheduler.RecoverySuccesses, err = readInt(schedulerRaw, "recoverySuccesses", scheduler.RecoverySuccesses, "scheduler.recoverySuccesses", minOnly(1)); err != nil {
		return nil, err
	}
	if scheduler.TargetLatencyMs, err = readNumber(schedulerRaw, "targetLatencyMs", scheduler.TargetLatencyMs, "scheduler.targetLatencyMs", exclusiveMinOnly(0)); err != nil {
		return nil, err
	}
	if scheduler.LatencyAlpha, err = readNumber(schedulerRaw, "latencyAlpha", scheduler.LatencyAlpha, "scheduler.latencyAlpha", exclusiveMinMax(0, 1)); err != nil {
		return nil, err
	}
	if scheduler.BetaAlpha, err = readNumber(schedulerRaw, "betaAlpha", scheduler.BetaAlpha, "scheduler.betaAlpha", minOnly(0)); err != nil {
		return nil, err
	}
	if scheduler.BetaBeta, err = readNumber(schedulerRaw, "betaBeta", scheduler.BetaBeta, "scheduler.betaBeta", minOnly(0)); err != nil {
		return nil, err
	}
	if scheduler.OpenAfterConsecutiveFailures, err = readInt(schedulerRaw, "openAfterConsecutiveFailures", scheduler.OpenAfterConsecutiveFailures, "scheduler.openAfterConsecutiveFailures", minOnly(1)); err != nil {
		return nil, err
	}

	healthRaw, err := readObject(root, "health", "health")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(healthRaw, []string{"activeProbe", "passiveTracking"}, "health"); err != nil {
		return nil, err
	}
	activeProbe, err := readBool(healthRaw, "activeProbe", false, "health.activeProbe")
	if err != nil {
		return nil, err
	}
	passiveTracking, err := readBool(healthRaw, "passiveTracking", true, "health.passiveTracking")
	if err != nil {
		return nil, err
	}
	health := HealthConfig{ActiveProbe: activeProbe, PassiveTracking: passiveTracking}

	retryRaw, err := readObject(root, "retry", "retry")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(retryRaw, []string{"retryableMethods", "retryableStatuses", "maxAttempts", "backoffBaseMs", "backoffMaxMs", "jitter"}, "retry"); err != nil {
		return nil, err
	}
	retry := DefaultRetryConfig()
	if retry.RetryableMethods, err = readStringSlice(retryRaw, "retryableMethods", retry.RetryableMethods, "retry.retryableMethods"); err != nil {
		return nil, err
	}
	if retry.RetryableStatuses, err = readIntSlice(retryRaw, "retryableStatuses", retry.RetryableStatuses, "retry.retryableStatuses"); err != nil {
		return nil, err
	}
	if retry.MaxAttempts, err = readInt(retryRaw, "maxAttempts", retry.MaxAttempts, "retry.maxAttempts", minOnly(1)); err != nil {
		return nil, err
	}
	if retry.BackoffBaseMs, err = readInt(retryRaw, "backoffBaseMs", retry.BackoffBaseMs, "retry.backoffBaseMs", minOnly(0)); err != nil {
		return nil, err
	}
	if retry.BackoffMaxMs, err = readInt(retryRaw, "backoffMaxMs", retry.BackoffMaxMs, "retry.backoffMaxMs", minOnly(0)); err != nil {
		return nil, err
	}
	if retry.Jitter, err = readBool(retryRaw, "jitter", retry.Jitter, "retry.jitter"); err != nil {
		return nil, err
	}

	loggingRaw, err := readObject(root, "logging", "logging")
	if err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(loggingRaw, []string{"level", "requestMetrics", "sensitiveHeaders"}, "logging"); err != nil {
		return nil, err
	}
	logLevel, err := readString(loggingRaw, "level", "INFO", "logging.level")
	if err != nil {
		return nil, err
	}
	requestMetrics, err := readBool(loggingRaw, "requestMetrics", true, "logging.requestMetrics")
	if err != nil {
		return nil, err
	}
	sensitiveHeaders, err := readBool(loggingRaw, "sensitiveHeaders", false, "logging.sensitiveHeaders")
	if err != nil {
		return nil, err
	}
	logging := LoggingConfig{Level: logLevel, RequestMetrics: requestMetrics, SensitiveHeaders: sensitiveHeaders}

	config := NormalizedConfig{
		Version: 1,
		Client:  client,
		Auth: AuthConfig{
			KeyID:     keyID,
			SecretEnv: secretEnv,
			Secret:    secret,
		},
		NodesFile:    nodesFile,
		PoliciesFile: policiesFile,
		Scheduler:    scheduler,
		Health:       health,
		Retry:        retry,
		Logging:      logging,
	}

	nodes, err := NormalizeNodes(rawNodes)
	if err != nil {
		return nil, err
	}
	policyDefaults, policies, err := NormalizePolicies(rawPolicies, client)
	if err != nil {
		return nil, err
	}

	return &ResolvedConfig{
		Config:         config,
		Nodes:          nodes,
		PolicyDefaults: policyDefaults,
		Policies:       policies,
		ResolvedSecret: resolveSecret(config, "", nil),
	}, nil
}

// ResolveConfig is an alias for NormalizeConfig.
func ResolveConfig(rawConfig, rawNodes, rawPolicies any) (*ResolvedConfig, error) {
	return NormalizeConfig(rawConfig, rawNodes, rawPolicies)
}

// ParseYAML decodes a YAML document into generic Go values (maps, slices and
// scalars) suitable for NormalizeConfig.
func ParseYAML(data []byte) (any, error) {
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, configErrorf("failed to parse YAML: %v", err)
	}
	if raw == nil {
		return nil, configErrorf("YAML document is empty")
	}
	return deepConvert(raw), nil
}

func deepConvert(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = deepConvert(item)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[fmt.Sprint(key)] = deepConvert(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = deepConvert(item)
		}
		return out
	default:
		return value
	}
}

func toRawAny(value any) (any, error) {
	switch value.(type) {
	case nil, map[string]any, []any, string, bool, float64, int, int64:
		return deepConvert(value), nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, configErrorf("failed to encode configuration: %v", err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, configErrorf("failed to decode configuration: %v", err)
	}
	return out, nil
}

func policiesConfigToRaw(cfg *PoliciesConfig) (any, error) {
	raw, err := toRawAny(cfg)
	if err != nil {
		return nil, err
	}
	root, ok := toMapValue(raw)
	if !ok {
		return nil, configErrorf("policies configuration must be an object")
	}
	if f, ok := numberValue(root["version"]); !ok || f == 0 {
		root["version"] = 1
	}
	if value, present := root["defaults"]; !present || value == nil {
		delete(root, "defaults")
	}
	if value, present := root["policies"]; !present || value == nil {
		root["policies"] = []any{}
	}
	return root, nil
}

func loadYAMLFile(path, label string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &ConfigError{Message: "failed to read " + label + " " + path, Cause: err}
	}
	raw, err := ParseYAML(data)
	if err != nil {
		return nil, &ConfigError{Message: "failed to parse " + label + " " + path, Cause: err}
	}
	return raw, nil
}

// LoadConfigFile reads a YAML configuration file, resolves nodesFile and
// policiesFile relative to the config file directory and returns the resolved
// configuration. The authentication secret is resolved from the literal
// auth.secret value or the environment variable named by auth.secretEnv into
// ResolvedSecret while Config.Auth.Secret stays null unless a literal secret
// was written in the file.
func LoadConfigFile(path string) (*ResolvedConfig, error) {
	rawMain, err := loadYAMLFile(path, "config file")
	if err != nil {
		return nil, err
	}
	preliminary, err := NormalizeConfig(rawMain, nil, nil)
	if err != nil {
		return nil, err
	}
	baseDir := filepath.Dir(path)
	var rawNodes any
	if preliminary.Config.NodesFile != nil && *preliminary.Config.NodesFile != "" {
		nodesPath := *preliminary.Config.NodesFile
		if !filepath.IsAbs(nodesPath) {
			nodesPath = filepath.Join(baseDir, nodesPath)
		}
		rawNodes, err = loadYAMLFile(nodesPath, "nodes file")
		if err != nil {
			return nil, err
		}
	}
	var rawPolicies any
	if preliminary.Config.PoliciesFile != nil && *preliminary.Config.PoliciesFile != "" {
		policiesPath := *preliminary.Config.PoliciesFile
		if !filepath.IsAbs(policiesPath) {
			policiesPath = filepath.Join(baseDir, policiesPath)
		}
		rawPolicies, err = loadYAMLFile(policiesPath, "policies file")
		if err != nil {
			return nil, err
		}
	}
	return NormalizeConfig(rawMain, rawNodes, rawPolicies)
}

func resolveSecret(config NormalizedConfig, explicit string, env map[string]string) string {
	if explicit != "" {
		return explicit
	}
	if config.Auth.Secret != nil && *config.Auth.Secret != "" {
		return *config.Auth.Secret
	}
	if env != nil {
		return env[config.Auth.SecretEnv]
	}
	return os.Getenv(config.Auth.SecretEnv)
}
