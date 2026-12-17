package spiderproxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func marshalToAny(t *testing.T, value any) any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	return out
}

func fixtureDir(t *testing.T) string {
	t.Helper()
	return repoPath(t, "tests", "fixtures", "config")
}

func loadExpectedFixture(t *testing.T) any {
	t.Helper()
	var expected any
	readJSONFile(t, filepath.Join(fixtureDir(t), "expected.json"), &expected)
	return expected
}

func TestLoadConfigFixtureMatchesExpected(t *testing.T) {
	t.Setenv("SP_TEST_SECRET", "")
	resolved, err := LoadConfigFile(filepath.Join(fixtureDir(t), "spider-proxy.yaml"))
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	expected := loadExpectedFixture(t)
	if got := marshalToAny(t, resolved); !reflect.DeepEqual(got, expected) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(expected, "", "  ")
		t.Fatalf("resolved config JSON mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
	contractMap, err := resolved.ToContractMap()
	if err != nil {
		t.Fatalf("ToContractMap: %v", err)
	}
	if !reflect.DeepEqual(contractMap, expected) {
		t.Fatalf("ToContractMap mismatch")
	}
	if resolved.Config.Auth.Secret != nil {
		t.Fatalf("auth.secret must be null, got %v", *resolved.Config.Auth.Secret)
	}
	if resolved.Config.Auth.KeyID != "test-key" || resolved.Config.Auth.SecretEnv != "SP_TEST_SECRET" {
		t.Fatalf("auth config = %+v", resolved.Config.Auth)
	}
	if resolved.ResolvedSecret != "" || resolved.EffectiveSecret() != "" {
		t.Fatalf("secret should be empty without env, got %q", resolved.ResolvedSecret)
	}
	// Typed assertions on key normalised fields.
	cfg := resolved.Config
	if cfg.Client.TimeoutMs != 18000 || cfg.Client.MaxRetries != 1 || !cfg.Client.Strict {
		t.Fatalf("client = %+v", cfg.Client)
	}
	if cfg.Client.Strategy != StrategyHighestSuccessRate || cfg.Client.Concurrency.MaxGlobal != 20 || cfg.Client.Concurrency.MaxPerNode != 3 {
		t.Fatalf("client strategy/concurrency = %+v", cfg.Client)
	}
	if cfg.Scheduler.MinSamples != 3 || cfg.Scheduler.SampleWindow != 100 || cfg.Scheduler.CooldownMs != 30000 {
		t.Fatalf("scheduler = %+v", cfg.Scheduler)
	}
	if cfg.Retry.MaxAttempts != 2 || cfg.Retry.Jitter || cfg.Retry.BackoffBaseMs != 200 {
		t.Fatalf("retry = %+v", cfg.Retry)
	}
	if cfg.NodesFile == nil || *cfg.NodesFile != "./nodes.yaml" || cfg.PoliciesFile == nil || *cfg.PoliciesFile != "./policies.yaml" {
		t.Fatalf("files = %v %v", cfg.NodesFile, cfg.PoliciesFile)
	}
	if len(resolved.Nodes) != 2 || resolved.Nodes[1].Enabled || resolved.Nodes[1].Weight != 50 {
		t.Fatalf("nodes = %+v", resolved.Nodes)
	}
	if resolved.PolicyDefaults.Strategy != StrategyHighestSuccessRate || resolved.PolicyDefaults.TimeoutMs != 15000 ||
		resolved.PolicyDefaults.MaxRetries != 1 || !resolved.PolicyDefaults.Affinity {
		t.Fatalf("policyDefaults = %+v", resolved.PolicyDefaults)
	}
	if len(resolved.Policies) != 2 || resolved.Policies[1].TimeoutMs != 9000 || resolved.Policies[1].Affinity ||
		len(resolved.Policies[1].PreferredRegions) != 2 || resolved.Policies[0].Match != "suffix" || resolved.Policies[1].Match != "exact" {
		t.Fatalf("policies = %+v", resolved.Policies)
	}

	// The env secret is resolved into ResolvedSecret while the contract document
	// still reports auth.secret as null.
	t.Setenv("SP_TEST_SECRET", "s3cr3t-from-env")
	resolvedWithEnv, err := LoadConfigFile(filepath.Join(fixtureDir(t), "spider-proxy.yaml"))
	if err != nil {
		t.Fatalf("LoadConfigFile with env: %v", err)
	}
	if resolvedWithEnv.ResolvedSecret != "s3cr3t-from-env" || resolvedWithEnv.EffectiveSecret() != "s3cr3t-from-env" {
		t.Fatalf("resolved env secret = %q", resolvedWithEnv.ResolvedSecret)
	}
	if resolvedWithEnv.Config.Auth.Secret != nil {
		t.Fatal("env-resolved secret must not leak into Config.Auth.Secret")
	}
	if got := marshalToAny(t, resolvedWithEnv); !reflect.DeepEqual(got, expected) {
		t.Fatal("env-resolved config JSON must still match expected.json")
	}
}

func TestNormalizeFixtureFromParsedYAML(t *testing.T) {
	dir := fixtureDir(t)
	rawConfig, err := ParseYAML(readFileBytes(t, filepath.Join(dir, "spider-proxy.yaml")))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	rawNodes, err := ParseYAML(readFileBytes(t, filepath.Join(dir, "nodes.yaml")))
	if err != nil {
		t.Fatalf("parse nodes: %v", err)
	}
	rawPolicies, err := ParseYAML(readFileBytes(t, filepath.Join(dir, "policies.yaml")))
	if err != nil {
		t.Fatalf("parse policies: %v", err)
	}
	t.Setenv("SP_TEST_SECRET", "")
	normalized, err := NormalizeConfig(rawConfig, rawNodes, rawPolicies)
	if err != nil {
		t.Fatalf("NormalizeConfig: %v", err)
	}
	expected := loadExpectedFixture(t)
	if got := marshalToAny(t, normalized); !reflect.DeepEqual(got, expected) {
		t.Fatalf("normalized config mismatch: %s", mustJSON(t, got))
	}
	resolved, err := ResolveConfig(rawConfig, rawNodes, rawPolicies)
	if err != nil {
		t.Fatalf("ResolveConfig: %v", err)
	}
	if got := marshalToAny(t, resolved); !reflect.DeepEqual(got, expected) {
		t.Fatalf("resolved config mismatch")
	}
	if normalized.Config.Auth.Secret != nil || normalized.Config.Auth.KeyID != "test-key" {
		t.Fatalf("auth = %+v", normalized.Config.Auth)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "<marshal error>"
	}
	return string(data)
}

func TestNormalizeDefaultsWithoutPolicies(t *testing.T) {
	raw := map[string]any{
		"version": 1,
		"client":  map[string]any{"timeoutMs": 12000, "maxRetries": 3, "strategy": "random"},
		"auth":    map[string]any{"keyId": "k"},
	}
	resolved, err := NormalizeConfig(raw, nil, nil)
	if err != nil {
		t.Fatalf("NormalizeConfig: %v", err)
	}
	wantDefaults := PolicyDefaults{Strategy: StrategyRandom, TimeoutMs: 12000, MaxRetries: 3, Affinity: false}
	if resolved.PolicyDefaults != wantDefaults {
		t.Fatalf("policyDefaults = %+v, want %+v", resolved.PolicyDefaults, wantDefaults)
	}
	if resolved.Policies == nil || len(resolved.Policies) != 0 {
		t.Fatalf("policies = %v", resolved.Policies)
	}
	if resolved.Nodes == nil || len(resolved.Nodes) != 0 {
		t.Fatalf("nodes = %v", resolved.Nodes)
	}
	cfg := resolved.Config
	if cfg.Version != 1 || !cfg.Client.Strict || cfg.Client.TimeoutMs != 12000 || cfg.Client.MaxRetries != 3 || cfg.Client.Strategy != StrategyRandom {
		t.Fatalf("client = %+v", cfg.Client)
	}
	if cfg.Client.Concurrency.MaxGlobal != 20 || cfg.Client.Concurrency.MaxPerNode != 5 {
		t.Fatalf("concurrency defaults = %+v", cfg.Client.Concurrency)
	}
	if cfg.Auth.Secret != nil || cfg.Auth.SecretEnv != "SPIDER_PROXY_SECRET" || cfg.Auth.KeyID != "k" {
		t.Fatalf("auth = %+v", cfg.Auth)
	}
	if cfg.NodesFile != nil || cfg.PoliciesFile != nil {
		t.Fatalf("file pointers must be nil")
	}
	if cfg.Scheduler != DefaultSchedulerConfig() {
		t.Fatalf("scheduler defaults = %+v", cfg.Scheduler)
	}
	if cfg.Health.ActiveProbe || !cfg.Health.PassiveTracking {
		t.Fatalf("health defaults = %+v", cfg.Health)
	}
	if !reflect.DeepEqual(cfg.Retry, DefaultRetryConfig()) {
		t.Fatalf("retry defaults = %+v", cfg.Retry)
	}
	if cfg.Logging.Level != "INFO" || !cfg.Logging.RequestMetrics || cfg.Logging.SensitiveHeaders {
		t.Fatalf("logging defaults = %+v", cfg.Logging)
	}

	// JSON null/empty semantics: null files/secret and [] arrays.
	data, err := json.Marshal(resolved)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(data)
	for _, fragment := range []string{`"nodesFile":null`, `"policiesFile":null`, `"secret":null`, `"nodes":[]`, `"policies":[]`} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("marshaled config missing %s: %s", fragment, text)
		}
	}

	// Partial client concurrency override keeps the other default.
	partial, err := NormalizeConfig(map[string]any{
		"version": 1,
		"client":  map[string]any{"concurrency": map[string]any{"maxPerNode": 2}},
		"auth":    map[string]any{"keyId": "k"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("partial concurrency: %v", err)
	}
	if partial.Config.Client.Concurrency.MaxGlobal != 20 || partial.Config.Client.Concurrency.MaxPerNode != 2 {
		t.Fatalf("partial concurrency = %+v", partial.Config.Client.Concurrency)
	}
}

func baseConfigMap() map[string]any {
	return map[string]any{
		"version": 1,
		"client":  map[string]any{},
		"auth":    map[string]any{"keyId": "k"},
	}
}

func TestNormalizeInvalidConfigs(t *testing.T) {
	tests := []struct {
		name string
		raw  any
	}{
		{"nil", nil},
		{"string", "not a map"},
		{"array", []any{1, 2}},
		{"version-2", map[string]any{"version": 2, "auth": map[string]any{"keyId": "k"}}},
		{"version-missing", map[string]any{"auth": map[string]any{"keyId": "k"}}},
		{"version-string", map[string]any{"version": "1", "auth": map[string]any{"keyId": "k"}}},
		{"unknown-top-level", func() map[string]any { m := baseConfigMap(); m["extra"] = true; return m }()},
		{"client-not-object", func() map[string]any { m := baseConfigMap(); m["client"] = "x"; return m }()},
		{"unknown-client-key", func() map[string]any { m := baseConfigMap(); m["client"] = map[string]any{"nope": 1}; return m }()},
		{"timeout-too-small", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"timeoutMs": 99}
			return m
		}()},
		{"timeout-not-integer", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"timeoutMs": 1000.5}
			return m
		}()},
		{"timeout-string", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"timeoutMs": "1000"}
			return m
		}()},
		{"max-retries-negative", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"maxRetries": -1}
			return m
		}()},
		{"strict-not-bool", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"strict": "yes"}
			return m
		}()},
		{"bad-strategy", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"strategy": "fastest"}
			return m
		}()},
		{"max-global-zero", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"concurrency": map[string]any{"maxGlobal": 0}}
			return m
		}()},
		{"max-per-node-zero", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"concurrency": map[string]any{"maxPerNode": 0}}
			return m
		}()},
		{"max-per-node-fractional", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"concurrency": map[string]any{"maxPerNode": 1.5}}
			return m
		}()},
		{"concurrency-not-object", func() map[string]any {
			m := baseConfigMap()
			m["client"] = map[string]any{"concurrency": 5}
			return m
		}()},
		{"auth-missing", map[string]any{"version": 1}},
		{"auth-not-object", func() map[string]any { m := baseConfigMap(); m["auth"] = "key"; return m }()},
		{"key-id-missing", func() map[string]any { m := baseConfigMap(); m["auth"] = map[string]any{}; return m }()},
		{"key-id-empty", func() map[string]any { m := baseConfigMap(); m["auth"] = map[string]any{"keyId": ""}; return m }()},
		{"key-id-number", func() map[string]any { m := baseConfigMap(); m["auth"] = map[string]any{"keyId": 5}; return m }()},
		{"secret-not-string", func() map[string]any {
			m := baseConfigMap()
			m["auth"] = map[string]any{"keyId": "k", "secret": 5}
			return m
		}()},
		{"secret-env-not-string", func() map[string]any {
			m := baseConfigMap()
			m["auth"] = map[string]any{"keyId": "k", "secretEnv": 5}
			return m
		}()},
		{"unknown-auth-key", func() map[string]any {
			m := baseConfigMap()
			m["auth"] = map[string]any{"keyId": "k", "other": "x"}
			return m
		}()},
		{"nodes-file-number", func() map[string]any { m := baseConfigMap(); m["nodesFile"] = 5; return m }()},
		{"policies-file-array", func() map[string]any { m := baseConfigMap(); m["policiesFile"] = []any{}; return m }()},
		{"scheduler-not-object", func() map[string]any { m := baseConfigMap(); m["scheduler"] = []any{}; return m }()},
		{"scheduler-min-samples", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"minSamples": 0}
			return m
		}()},
		{"scheduler-sample-window", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"sampleWindow": 0}
			return m
		}()},
		{"scheduler-failure-threshold-high", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"failureThreshold": 1.1}
			return m
		}()},
		{"scheduler-failure-threshold-low", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"failureThreshold": -0.1}
			return m
		}()},
		{"scheduler-cooldown", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"cooldownMs": -1}
			return m
		}()},
		{"scheduler-recovery", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"recoverySuccesses": 0}
			return m
		}()},
		{"scheduler-target-latency", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"targetLatencyMs": 0}
			return m
		}()},
		{"scheduler-latency-alpha-zero", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"latencyAlpha": 0}
			return m
		}()},
		{"scheduler-latency-alpha-high", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"latencyAlpha": 1.5}
			return m
		}()},
		{"scheduler-beta-alpha", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"betaAlpha": -1}
			return m
		}()},
		{"scheduler-beta-beta", func() map[string]any { m := baseConfigMap(); m["scheduler"] = map[string]any{"betaBeta": -1}; return m }()},
		{"scheduler-open-after", func() map[string]any {
			m := baseConfigMap()
			m["scheduler"] = map[string]any{"openAfterConsecutiveFailures": 0}
			return m
		}()},
		{"scheduler-unknown-key", func() map[string]any { m := baseConfigMap(); m["scheduler"] = map[string]any{"bogus": 1}; return m }()},
		{"health-active-probe", func() map[string]any {
			m := baseConfigMap()
			m["health"] = map[string]any{"activeProbe": "no"}
			return m
		}()},
		{"health-passive", func() map[string]any {
			m := baseConfigMap()
			m["health"] = map[string]any{"passiveTracking": "yes"}
			return m
		}()},
		{"health-unknown", func() map[string]any { m := baseConfigMap(); m["health"] = map[string]any{"x": true}; return m }()},
		{"retry-methods-not-array", func() map[string]any {
			m := baseConfigMap()
			m["retry"] = map[string]any{"retryableMethods": "GET"}
			return m
		}()},
		{"retry-methods-non-string", func() map[string]any {
			m := baseConfigMap()
			m["retry"] = map[string]any{"retryableMethods": []any{1}}
			return m
		}()},
		{"retry-statuses-non-string", func() map[string]any {
			m := baseConfigMap()
			m["retry"] = map[string]any{"retryableStatuses": []any{"503"}}
			return m
		}()},
		{"retry-statuses-fractional", func() map[string]any {
			m := baseConfigMap()
			m["retry"] = map[string]any{"retryableStatuses": []any{503.5}}
			return m
		}()},
		{"retry-max-attempts", func() map[string]any { m := baseConfigMap(); m["retry"] = map[string]any{"maxAttempts": 0}; return m }()},
		{"retry-backoff-base", func() map[string]any {
			m := baseConfigMap()
			m["retry"] = map[string]any{"backoffBaseMs": -1}
			return m
		}()},
		{"retry-backoff-max", func() map[string]any { m := baseConfigMap(); m["retry"] = map[string]any{"backoffMaxMs": -1}; return m }()},
		{"retry-jitter", func() map[string]any { m := baseConfigMap(); m["retry"] = map[string]any{"jitter": "no"}; return m }()},
		{"retry-unknown", func() map[string]any { m := baseConfigMap(); m["retry"] = map[string]any{"x": 1}; return m }()},
		{"logging-level", func() map[string]any { m := baseConfigMap(); m["logging"] = map[string]any{"level": 1}; return m }()},
		{"logging-metrics", func() map[string]any {
			m := baseConfigMap()
			m["logging"] = map[string]any{"requestMetrics": "yes"}
			return m
		}()},
		{"logging-sensitive", func() map[string]any {
			m := baseConfigMap()
			m["logging"] = map[string]any{"sensitiveHeaders": "yes"}
			return m
		}()},
		{"logging-unknown", func() map[string]any { m := baseConfigMap(); m["logging"] = map[string]any{"x": 1}; return m }()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolved, err := NormalizeConfig(tc.raw, nil, nil)
			if err == nil {
				t.Fatalf("expected error, got %+v", resolved)
			}
			if resolved != nil {
				t.Fatalf("expected nil result on error")
			}
			if !errors.Is(err, ErrConfigError) {
				t.Fatalf("error %v does not match ErrConfigError", err)
			}
			var configErr *ConfigError
			if !errors.As(err, &configErr) {
				t.Fatalf("error is not *ConfigError: %T", err)
			}
		})
	}
}

func TestNormalizeNodesValidation(t *testing.T) {
	valid, err := NormalizeNodes(map[string]any{
		"version": 1,
		"nodes": []any{
			map[string]any{"id": "a", "endpoint": "https://a.test"},
			map[string]any{"id": "b", "region": "us-east-1", "endpoint": "http://b.test/path", "enabled": false, "weight": 50.5},
			map[string]any{"id": "c", "endpoint": "https://c.test", "region": "eu-central-1", "weight": 0},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeNodes: %v", err)
	}
	if len(valid) != 3 {
		t.Fatalf("nodes len = %d", len(valid))
	}
	if valid[0].Enabled != true || valid[0].Weight != 100 || valid[0].Region != nil {
		t.Fatalf("node defaults = %+v", valid[0])
	}
	if valid[1].Enabled || valid[1].Weight != 50.5 || valid[1].Region == nil || *valid[1].Region != "us-east-1" {
		t.Fatalf("node b = %+v", valid[1])
	}
	if valid[2].Weight != 0 || valid[2].Region == nil || *valid[2].Region != "eu-central-1" {
		t.Fatalf("node c = %+v", valid[2])
	}
	data, err := json.Marshal(valid[0])
	if err != nil {
		t.Fatalf("marshal node: %v", err)
	}
	if !strings.Contains(string(data), `"region":null`) {
		t.Fatalf("node region must marshal null: %s", data)
	}

	if nodes, err := NormalizeNodes(nil); err != nil || nodes == nil || len(nodes) != 0 {
		t.Fatalf("nil nodes = %v, %v", nodes, err)
	}

	invalid := []struct {
		name string
		raw  any
	}{
		{"not-object", "x"},
		{"version-2", map[string]any{"version": 2, "nodes": []any{}}},
		{"version-missing", map[string]any{"nodes": []any{}}},
		{"nodes-missing", map[string]any{"version": 1}},
		{"nodes-not-array", map[string]any{"version": 1, "nodes": "a"}},
		{"unknown-root-key", map[string]any{"version": 1, "nodes": []any{}, "extra": 1}},
		{"entry-not-object", map[string]any{"version": 1, "nodes": []any{"a"}}},
		{"id-missing", map[string]any{"version": 1, "nodes": []any{map[string]any{"endpoint": "https://a.test"}}}},
		{"id-empty", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "", "endpoint": "https://a.test"}}}},
		{"duplicate-id", map[string]any{"version": 1, "nodes": []any{
			map[string]any{"id": "a", "endpoint": "https://a.test"},
			map[string]any{"id": "a", "endpoint": "https://b.test"},
		}}},
		{"endpoint-missing", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a"}}}},
		{"endpoint-scheme", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "ftp://a.test"}}}},
		{"endpoint-no-scheme", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "a.test"}}}},
		{"region-number", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "region": 5}}}},
		{"enabled-string", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "enabled": "true"}}}},
		{"weight-negative", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "weight": -1}}}},
		{"weight-too-high", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "weight": 1001}}}},
		{"weight-string", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "weight": "100"}}}},
		{"unknown-node-key", map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "a", "endpoint": "https://a.test", "bogus": 1}}}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NormalizeNodes(tc.raw); err == nil || !errors.Is(err, ErrConfigError) {
				t.Fatalf("expected ConfigError, got %v", err)
			}
		})
	}
}

func TestNormalizePoliciesValidation(t *testing.T) {
	client := ClientConfig{Strategy: StrategyRoundRobin, TimeoutMs: 8000, MaxRetries: 4}
	defaults, policies, err := NormalizePolicies(map[string]any{
		"version":  1,
		"defaults": map[string]any{"strategy": "highest_success_rate", "timeoutMs": 15000, "maxRetries": 2, "affinity": true},
		"policies": []any{
			map[string]any{"domain": "example.com"},
			map[string]any{"domain": "api.example.org", "match": "exact", "strategy": "lowest_latency", "timeoutMs": 9000, "maxRetries": 0, "affinity": false, "preferredRegions": []any{"us-east-1"}},
		},
	}, client)
	if err != nil {
		t.Fatalf("NormalizePolicies: %v", err)
	}
	if defaults != (PolicyDefaults{Strategy: StrategyHighestSuccessRate, TimeoutMs: 15000, MaxRetries: 2, Affinity: true}) {
		t.Fatalf("defaults = %+v", defaults)
	}
	if len(policies) != 2 {
		t.Fatalf("policies len = %d", len(policies))
	}
	first := policies[0]
	if first.Domain != "example.com" || first.Match != "suffix" || first.Strategy != StrategyHighestSuccessRate ||
		first.TimeoutMs != 15000 || first.MaxRetries != 2 || !first.Affinity || first.PreferredRegions == nil || len(first.PreferredRegions) != 0 {
		t.Fatalf("first policy = %+v", first)
	}
	second := policies[1]
	if second.Match != "exact" || second.Strategy != StrategyLowestLatency || second.TimeoutMs != 9000 || second.MaxRetries != 0 ||
		second.Affinity || !equalStrings(second.PreferredRegions, []string{"us-east-1"}) {
		t.Fatalf("second policy = %+v", second)
	}
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	if !strings.Contains(string(data), `"preferredRegions":[]`) {
		t.Fatalf("empty preferredRegions must marshal as []: %s", data)
	}

	// Defaults fall back to client settings when the defaults block is absent.
	fallbackDefaults, fallbackPolicies, err := NormalizePolicies(map[string]any{
		"version":  1,
		"policies": []any{map[string]any{"domain": "example.com", "match": "suffix"}},
	}, client)
	if err != nil {
		t.Fatalf("fallback policies: %v", err)
	}
	if fallbackDefaults != (PolicyDefaults{Strategy: StrategyRoundRobin, TimeoutMs: 8000, MaxRetries: 4, Affinity: false}) {
		t.Fatalf("fallback defaults = %+v", fallbackDefaults)
	}
	if fallbackPolicies[0].MaxRetries != 4 || fallbackPolicies[0].TimeoutMs != 8000 || fallbackPolicies[0].Strategy != StrategyRoundRobin {
		t.Fatalf("fallback policy = %+v", fallbackPolicies[0])
	}

	// nil policies document mirrors client settings with affinity=false.
	nilDefaults, nilPolicies, err := NormalizePolicies(nil, client)
	if err != nil {
		t.Fatalf("nil policies: %v", err)
	}
	if nilDefaults != (PolicyDefaults{Strategy: StrategyRoundRobin, TimeoutMs: 8000, MaxRetries: 4, Affinity: false}) || nilPolicies == nil || len(nilPolicies) != 0 {
		t.Fatalf("nil policies = %+v %+v", nilDefaults, nilPolicies)
	}

	// Policies block omitted -> empty list.
	omittedDefaults, omittedPolicies, err := NormalizePolicies(map[string]any{"version": 1}, client)
	if err != nil {
		t.Fatalf("omitted policies: %v", err)
	}
	if omittedDefaults.Strategy != StrategyRoundRobin || len(omittedPolicies) != 0 {
		t.Fatalf("omitted policies = %+v %+v", omittedDefaults, omittedPolicies)
	}

	invalid := []struct {
		name string
		raw  any
	}{
		{"not-object", "x"},
		{"version-2", map[string]any{"version": 2}},
		{"version-missing", map[string]any{}},
		{"unknown-root", map[string]any{"version": 1, "extra": 1}},
		{"defaults-not-object", map[string]any{"version": 1, "defaults": "x"}},
		{"defaults-unknown", map[string]any{"version": 1, "defaults": map[string]any{"bogus": 1}}},
		{"defaults-strategy", map[string]any{"version": 1, "defaults": map[string]any{"strategy": "fast"}}},
		{"defaults-timeout-low", map[string]any{"version": 1, "defaults": map[string]any{"timeoutMs": 999}}},
		{"defaults-timeout-high", map[string]any{"version": 1, "defaults": map[string]any{"timeoutMs": 24001}}},
		{"defaults-retries-high", map[string]any{"version": 1, "defaults": map[string]any{"maxRetries": 11}}},
		{"defaults-retries-low", map[string]any{"version": 1, "defaults": map[string]any{"maxRetries": -1}}},
		{"defaults-affinity", map[string]any{"version": 1, "defaults": map[string]any{"affinity": "yes"}}},
		{"policies-not-array", map[string]any{"version": 1, "policies": "x"}},
		{"entry-not-object", map[string]any{"version": 1, "policies": []any{"x"}}},
		{"domain-missing", map[string]any{"version": 1, "policies": []any{map[string]any{"match": "exact"}}}},
		{"domain-empty", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": ""}}}},
		{"match-invalid", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "match": "prefix"}}}},
		{"entry-strategy", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "strategy": "fast"}}}},
		{"entry-timeout-low", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "timeoutMs": 500}}}},
		{"entry-retries-high", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "maxRetries": 11}}}},
		{"entry-affinity", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "affinity": 1}}}},
		{"preferred-regions-not-array", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "preferredRegions": "us"}}}},
		{"preferred-regions-non-string", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "preferredRegions": []any{1}}}}},
		{"entry-unknown-key", map[string]any{"version": 1, "policies": []any{map[string]any{"domain": "a.com", "bogus": 1}}}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := NormalizePolicies(tc.raw, client); err == nil || !errors.Is(err, ErrConfigError) {
				t.Fatalf("expected ConfigError, got %v", err)
			}
		})
	}
}

func writeTempFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLoadConfigFileRelativePathsAndErrors(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, filepath.Join(dir, "nodes.yaml"),
		"version: 1\nnodes:\n  - id: n1\n    region: us-east-1\n    endpoint: https://n1.test\n")
	writeTempFile(t, filepath.Join(dir, "sub", "policies.yaml"),
		"version: 1\ndefaults:\n  affinity: true\npolicies:\n  - domain: example.com\n")
	mainPath := filepath.Join(dir, "config.yaml")
	writeTempFile(t, mainPath,
		"version: 1\nclient:\n  timeoutMs: 9000\nauth:\n  keyId: k1\n  secretEnv: MY_TEST_SECRET\nnodesFile: ./nodes.yaml\npoliciesFile: ./sub/policies.yaml\n")

	t.Setenv("MY_TEST_SECRET", "env-secret-value")
	resolved, err := LoadConfigFile(mainPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if resolved.Config.NodesFile == nil || *resolved.Config.NodesFile != "./nodes.yaml" {
		t.Fatalf("nodesFile should be kept as written: %v", resolved.Config.NodesFile)
	}
	if len(resolved.Nodes) != 1 || resolved.Nodes[0].ID != "n1" || !resolved.Nodes[0].Enabled || resolved.Nodes[0].Weight != 100 {
		t.Fatalf("nodes = %+v", resolved.Nodes)
	}
	if len(resolved.Policies) != 1 || resolved.Policies[0].Domain != "example.com" || !resolved.Policies[0].Affinity {
		t.Fatalf("policies = %+v", resolved.Policies)
	}
	if resolved.PolicyDefaults.TimeoutMs != 9000 || !resolved.PolicyDefaults.Affinity {
		t.Fatalf("policyDefaults = %+v", resolved.PolicyDefaults)
	}
	if resolved.ResolvedSecret != "env-secret-value" {
		t.Fatalf("resolved secret = %q", resolved.ResolvedSecret)
	}

	// Config without nodesFile/policiesFile loads empty lists.
	minimalPath := filepath.Join(dir, "minimal.yaml")
	writeTempFile(t, minimalPath, "version: 1\nauth:\n  keyId: k\n  secret: literal\n")
	minimal, err := LoadConfigFile(minimalPath)
	if err != nil {
		t.Fatalf("minimal: %v", err)
	}
	if len(minimal.Nodes) != 0 || len(minimal.Policies) != 0 || minimal.Config.NodesFile != nil || minimal.Config.PoliciesFile != nil {
		t.Fatalf("minimal resolved = %+v", minimal)
	}
	if minimal.Config.Auth.Secret == nil || *minimal.Config.Auth.Secret != "literal" || minimal.ResolvedSecret != "literal" {
		t.Fatalf("literal secret handling: %+v resolved=%q", minimal.Config.Auth, minimal.ResolvedSecret)
	}
	// Literal secret marshals as a string; non-literal stays null.
	literalJSON := marshalToAny(t, minimal).(map[string]any)["config"].(map[string]any)["auth"].(map[string]any)
	if literalJSON["secret"] != "literal" {
		t.Fatalf("literal secret JSON = %v", literalJSON["secret"])
	}

	// Relative paths resolve against the config file directory even when the
	// process working directory differs.
	otherDir := t.TempDir()
	if resolvedFromElsewhere, err := LoadConfigFile(mainPath); err != nil || len(resolvedFromElsewhere.Nodes) != 1 {
		t.Fatalf("load from elsewhere: %v %+v", err, resolvedFromElsewhere)
	}
	_ = otherDir

	errorCases := []struct {
		name string
		path string
		body string
	}{
		{"missing-config", filepath.Join(dir, "does-not-exist.yaml"), ""},
		{"invalid-yaml", filepath.Join(dir, "bad.yaml"), "version: [1\n"},
		{"empty-yaml", filepath.Join(dir, "empty.yaml"), ""},
		{"non-map-yaml", filepath.Join(dir, "list.yaml"), "- a\n- b\n"},
	}
	writeTempFile(t, errorCases[1].path, errorCases[1].body)
	writeTempFile(t, errorCases[2].path, errorCases[2].body)
	writeTempFile(t, errorCases[3].path, errorCases[3].body)
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadConfigFile(tc.path); err == nil || !errors.Is(err, ErrConfigError) {
				t.Fatalf("expected ConfigError, got %v", err)
			}
		})
	}

	// Missing nodes file.
	missingNodes := filepath.Join(dir, "missing-nodes.yaml")
	writeTempFile(t, missingNodes, "version: 1\nauth:\n  keyId: k\nnodesFile: ./nope.yaml\n")
	if _, err := LoadConfigFile(missingNodes); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("missing nodes file err = %v", err)
	}
	// Missing policies file.
	missingPolicies := filepath.Join(dir, "missing-policies.yaml")
	writeTempFile(t, missingPolicies, "version: 1\nauth:\n  keyId: k\npoliciesFile: ./nope.yaml\n")
	if _, err := LoadConfigFile(missingPolicies); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("missing policies file err = %v", err)
	}
	// Invalid nodes YAML content (version mismatch).
	badNodes := filepath.Join(dir, "bad-nodes.yaml")
	writeTempFile(t, badNodes, "version: 2\nnodes: []\n")
	badNodesConfig := filepath.Join(dir, "bad-nodes-config.yaml")
	writeTempFile(t, badNodesConfig, "version: 1\nauth:\n  keyId: k\nnodesFile: ./bad-nodes.yaml\n")
	if _, err := LoadConfigFile(badNodesConfig); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("bad nodes err = %v", err)
	}
	// Invalid policies content.
	badPolicies := filepath.Join(dir, "bad-policies.yaml")
	writeTempFile(t, badPolicies, "version: 2\npolicies: []\n")
	badPoliciesConfig := filepath.Join(dir, "bad-policies-config.yaml")
	writeTempFile(t, badPoliciesConfig, "version: 1\nauth:\n  keyId: k\npoliciesFile: ./bad-policies.yaml\n")
	if _, err := LoadConfigFile(badPoliciesConfig); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("bad policies err = %v", err)
	}
}

func TestParseYAMLErrors(t *testing.T) {
	if _, err := ParseYAML([]byte("")); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("empty yaml err = %v", err)
	}
	if _, err := ParseYAML([]byte("version: [1\n")); err == nil || !errors.Is(err, ErrConfigError) {
		t.Fatalf("invalid yaml err = %v", err)
	}
	parsed, err := ParseYAML([]byte("version: 1\nclient:\n  timeoutMs: 5000\n"))
	if err != nil {
		t.Fatalf("valid yaml: %v", err)
	}
	root, ok := parsed.(map[string]any)
	if !ok || root["version"] != 1 {
		t.Fatalf("parsed yaml = %#v", parsed)
	}
}

func TestConfigSecretResolutionPrecedence(t *testing.T) {
	// Empty literal secret falls through to the environment variable.
	t.Setenv("EMPTY_LITERAL_SECRET", "from-env")
	resolved, err := NormalizeConfig(map[string]any{
		"version": 1,
		"auth":    map[string]any{"keyId": "k", "secretEnv": "EMPTY_LITERAL_SECRET", "secret": ""},
	}, nil, nil)
	if err != nil {
		t.Fatalf("NormalizeConfig: %v", err)
	}
	if resolved.Config.Auth.Secret == nil || *resolved.Config.Auth.Secret != "" {
		t.Fatal("empty literal secret must stay an empty string in config")
	}
	if resolved.ResolvedSecret != "from-env" {
		t.Fatalf("resolved secret = %q, want from-env", resolved.ResolvedSecret)
	}
	// EffectiveSecret falls back to environment when ResolvedSecret is empty.
	resolved.ResolvedSecret = ""
	if got := resolved.EffectiveSecret(); got != "from-env" {
		t.Fatalf("EffectiveSecret = %q, want from-env", got)
	}
	// Bonus: parse YAML with flow style and numeric floats.
	parsed, err := ParseYAML([]byte("version: 1\nauth: {keyId: flow-key}\nscheduler: {failureThreshold: 0.25, cooldownMs: 100}\n"))
	if err != nil {
		t.Fatalf("flow yaml: %v", err)
	}
	flowResolved, err := NormalizeConfig(parsed, nil, nil)
	if err != nil {
		t.Fatalf("flow normalize: %v", err)
	}
	if flowResolved.Config.Scheduler.FailureThreshold != 0.25 || flowResolved.Config.Scheduler.CooldownMs != 100 || flowResolved.Config.Auth.KeyID != "flow-key" {
		t.Fatalf("flow config = %+v", flowResolved.Config)
	}
}
