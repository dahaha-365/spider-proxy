package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract config (go) FAILED: "+format+"\n", args...)
	os.Exit(1)
}

func check(cond bool, format string, args ...any) {
	if !cond {
		failf(format, args...)
	}
}

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		failf("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func toAny(value any) any {
	data, err := json.Marshal(value)
	check(err == nil, "marshal: %v", err)
	var out any
	check(json.Unmarshal(data, &out) == nil, "unmarshal")
	return out
}

func main() {
	fixtureDir := filepath.Join(repoRoot(), "tests", "fixtures", "config")
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(fixtureDir, name))
		check(err == nil, "read %s: %v", name, err)
		return data
	}
	var expected any
	check(json.Unmarshal(read("expected.json"), &expected) == nil, "parse expected.json")
	checks := 0

	// LoadConfigFile resolves nodesFile/policiesFile relative to the config file.
	originalEnv, hadEnv := os.LookupEnv("SP_TEST_SECRET")
	os.Unsetenv("SP_TEST_SECRET")
	resolved, err := sp.LoadConfigFile(filepath.Join(fixtureDir, "spider-proxy.yaml"))
	check(err == nil, "LoadConfigFile: %v", err)
	check(reflect.DeepEqual(toAny(resolved), expected), "LoadConfigFile output does not match expected.json")
	contractMap, err := resolved.ToContractMap()
	check(err == nil, "ToContractMap: %v", err)
	check(reflect.DeepEqual(contractMap, expected), "ToContractMap does not match expected.json")
	check(resolved.Config.Auth.Secret == nil, "auth.secret must be null")
	check(resolved.Config.Auth.KeyID == "test-key", "auth.keyId = %q, want test-key", resolved.Config.Auth.KeyID)
	checks += 4

	// NormalizeConfig / ResolveConfig over parsed YAML documents.
	rawConfig, err := sp.ParseYAML(read("spider-proxy.yaml"))
	check(err == nil, "ParseYAML config: %v", err)
	rawNodes, err := sp.ParseYAML(read("nodes.yaml"))
	check(err == nil, "ParseYAML nodes: %v", err)
	rawPolicies, err := sp.ParseYAML(read("policies.yaml"))
	check(err == nil, "ParseYAML policies: %v", err)
	normalized, err := sp.NormalizeConfig(rawConfig, rawNodes, rawPolicies)
	check(err == nil, "NormalizeConfig: %v", err)
	check(reflect.DeepEqual(toAny(normalized), expected), "NormalizeConfig does not match expected.json")
	resolvedAlias, err := sp.ResolveConfig(rawConfig, rawNodes, rawPolicies)
	check(err == nil, "ResolveConfig: %v", err)
	check(reflect.DeepEqual(toAny(resolvedAlias), expected), "ResolveConfig does not match expected.json")
	checks += 3

	// No policies file: defaults mirror client settings with affinity=false and policies=[].
	noPolicies, err := sp.NormalizeConfig(map[string]any{
		"version": 1,
		"client":  map[string]any{"timeoutMs": 12000, "maxRetries": 3, "strategy": "random"},
		"auth":    map[string]any{"keyId": "k"},
	}, nil, nil)
	check(err == nil, "NormalizeConfig no policies: %v", err)
	wantDefaults := sp.PolicyDefaults{Strategy: sp.StrategyRandom, TimeoutMs: 12000, MaxRetries: 3, Affinity: false}
	check(noPolicies.PolicyDefaults == wantDefaults, "policyDefaults = %+v, want %+v", noPolicies.PolicyDefaults, wantDefaults)
	check(len(noPolicies.Policies) == 0 && noPolicies.Policies != nil, "policies should be an empty non-nil slice")
	checks += 2

	// Env secret resolution: ResolvedSecret is populated; contract JSON still has secret null.
	os.Setenv("SP_TEST_SECRET", "contract-env-secret")
	resolvedEnv, err := sp.LoadConfigFile(filepath.Join(fixtureDir, "spider-proxy.yaml"))
	check(err == nil, "LoadConfigFile with env: %v", err)
	check(resolvedEnv.ResolvedSecret == "contract-env-secret", "ResolvedSecret = %q", resolvedEnv.ResolvedSecret)
	check(reflect.DeepEqual(toAny(resolvedEnv), expected), "env-resolved config JSON must still match expected.json")
	if hadEnv {
		os.Setenv("SP_TEST_SECRET", originalEnv)
	} else {
		os.Unsetenv("SP_TEST_SECRET")
	}
	checks += 2

	// Invalid inputs are rejected with a ConfigError.
	invalid := []any{
		nil,
		map[string]any{"version": 2, "auth": map[string]any{"keyId": "k"}},
		map[string]any{"version": 1, "auth": map[string]any{"keyId": ""}},
	}
	rejected := 0
	for _, bad := range invalid {
		_, err := sp.NormalizeConfig(bad, nil, nil)
		check(err != nil && errors.Is(err, sp.ErrConfigError), "invalid config %v not rejected with ConfigError: %v", bad, err)
		rejected++
	}
	checks += rejected
	fmt.Printf("ok config (go): %d checks passed; fixture matches expected.json; %d invalid inputs rejected\n", checks, rejected)
}
