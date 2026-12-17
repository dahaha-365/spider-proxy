package spiderproxy

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now int64
}

func (c *fakeClock) Now() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(value int64) {
	c.mu.Lock()
	c.now = value
	c.mu.Unlock()
}

func (c *fakeClock) Advance(duration time.Duration) {
	c.mu.Lock()
	c.now += duration.Milliseconds()
	c.mu.Unlock()
}

func payloadTimeoutMs(t *testing.T, req TransportRequest) int {
	t.Helper()
	payload := decodePayload(t, req)
	return asInt(t, payloadOptionsMap(t, payload)["timeoutMs"])
}

func nodeSequence(requests []TransportRequest) []string {
	out := make([]string, 0, len(requests))
	for _, req := range requests {
		out = append(out, req.NodeID)
	}
	return out
}

func TestClientRetryBackoffAndSharedDeadline(t *testing.T) {
	t.Run("backoff-sequence-and-max-attempts", func(t *testing.T) {
		clock := &fakeClock{}
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_bo"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 200, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.TimeoutMs = 1000
			o.Clock = clock.Now
			o.Sleeper = func(d time.Duration) {
				sleeps = append(sleeps, d)
				clock.Advance(d)
			}
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeTargetConnectFailed {
			t.Fatalf("err = %v", err)
		}
		if len(sleeps) != 2 || sleeps[0] != 200*time.Millisecond || sleeps[1] != 400*time.Millisecond {
			t.Fatalf("sleeps = %v, want [200ms 400ms]", sleeps)
		}
		requests := transport.Requests()
		if got := nodeSequence(requests); !equalStrings(got, []string{"a", "b", "a"}) {
			t.Fatalf("node sequence = %v, want [a b a]", got)
		}
		for i, req := range requests {
			if timeout := payloadTimeoutMs(t, req); timeout != 1000 {
				t.Fatalf("attempt %d payload timeoutMs = %d, want 1000", i+1, timeout)
			}
		}
		// Clock advanced by the sleeps: 0 -> 200 -> 600.
		if clock.Now() != 600 {
			t.Fatalf("clock = %d, want 600", clock.Now())
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Failures != 1 || stats.Attempts != 3 || stats.Retries != 2 || stats.GatewayErrors != 3 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("stop-when-backoff-exceeds-remaining", func(t *testing.T) {
		clock := &fakeClock{}
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_bd"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 200, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.TimeoutMs = 500
			o.Clock = clock.Now
			o.Sleeper = func(d time.Duration) {
				sleeps = append(sleeps, d)
				clock.Advance(d)
			}
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		if len(sleeps) != 1 || sleeps[0] != 200*time.Millisecond {
			t.Fatalf("sleeps = %v, want [200ms]", sleeps)
		}
		requests := transport.Requests()
		if len(requests) != 2 {
			t.Fatalf("attempts = %d, want 2 (400ms backoff >= 300ms remaining)", len(requests))
		}
		if got := nodeSequence(requests); !equalStrings(got, []string{"a", "b"}) {
			t.Fatalf("node sequence = %v", got)
		}
		stats := client.Stats()
		if stats.Retries != 1 || stats.Attempts != 2 || stats.Failures != 1 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("payload-timeout-clamped-from-remaining-shared-deadline", func(t *testing.T) {
		clock := &fakeClock{}
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				clock.Set(500)
				return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_c"), nil
			}
			return okTarget("ok", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 200, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.TimeoutMs = 1200
			o.Clock = clock.Now
			o.Sleeper = func(d time.Duration) {
				sleeps = append(sleeps, d)
				clock.Advance(d)
			}
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		requests := transport.Requests()
		if len(requests) != 2 {
			t.Fatalf("attempts = %d, want 2", len(requests))
		}
		if got := payloadTimeoutMs(t, requests[0]); got != 1200 {
			t.Fatalf("attempt 1 payload timeoutMs = %d, want 1200", got)
		}
		if got := payloadTimeoutMs(t, requests[1]); got != 1000 {
			t.Fatalf("attempt 2 payload timeoutMs = %d, want 1000 (clamped from remaining 500)", got)
		}
		if len(sleeps) != 1 || sleeps[0] != 200*time.Millisecond {
			t.Fatalf("sleeps = %v", sleeps)
		}
		if clock.Now() != 700 {
			t.Fatalf("clock = %d, want 700", clock.Now())
		}
	})

	t.Run("payload-timeout-clamped-at-24000-for-large-timeouts", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a"), nil, func(o *Options) {
			o.TimeoutMs = 60000
		})
		if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := payloadTimeoutMs(t, transport.Requests()[0]); got != 24000 {
			t.Fatalf("payload timeoutMs = %d, want 24000", got)
		}
		if transport.Requests()[0].TimeoutMs != 60000 {
			t.Fatalf("transport timeoutMs = %d, want remaining 60000", transport.Requests()[0].TimeoutMs)
		}
	})

	t.Run("deadline-exceeded-returns-last-target-response", func(t *testing.T) {
		clock := &fakeClock{}
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return targetResponseWithStatus(503, "unavailable"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 100, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.TimeoutMs = 1000
			o.Clock = clock.Now
			o.Sleeper = func(d time.Duration) {
				sleeps = append(sleeps, d)
				clock.Set(1500) // jump past the overall deadline
			}
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil {
			t.Fatalf("expected last response, got error %v", err)
		}
		if resp.StatusCode != 503 || resp.Text() != "unavailable" || resp.NodeID != "a" {
			t.Fatalf("resp = %+v", resp)
		}
		if transport.RequestCount() != 1 {
			t.Fatalf("transport calls = %d, want 1", transport.RequestCount())
		}
		if len(sleeps) != 1 || sleeps[0] != 100*time.Millisecond {
			t.Fatalf("sleeps = %v", sleeps)
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Successes != 1 || stats.Failures != 0 || stats.Attempts != 1 || stats.Retries != 1 || stats.TargetErrors != 1 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("deadline-exceeded-before-any-attempt", func(t *testing.T) {
		calls := 0
		clock := func() int64 {
			calls++
			if calls <= 2 {
				return 0
			}
			return 5000
		}
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a"), nil, func(o *Options) {
			o.TimeoutMs = 1000
			o.Clock = clock
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeTargetTimeout || proxyErr.HTTPStatus != 504 || !proxyErr.Retryable {
			t.Fatalf("err = %+v", proxyErr)
		}
		if !errors.Is(err, ErrUpstream) {
			t.Fatal("timeout error must map to ErrUpstream")
		}
		if transport.RequestCount() != 0 {
			t.Fatalf("transport calls = %d, want 0", transport.RequestCount())
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Failures != 1 || stats.Attempts != 0 || stats.Retries != 0 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("backoff-max-cap", func(t *testing.T) {
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetTimeout, "slow", "req_cap"), nil
		}}
		client := newTestClient(t, transport, testNodes("a"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 2000, "backoffMaxMs": 3000, "maxAttempts": 4},
		}, func(o *Options) {
			o.MaxRetries = intPtr(3)
			o.TimeoutMs = 25000
			o.Sleeper = func(d time.Duration) { sleeps = append(sleeps, d) }
		})
		// Three consecutive failures open the single node (default scheduler
		// openAfterConsecutiveFailures=3), so the fourth attempt has no node.
		_, err := client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v, want ErrNoHealthyNodes after node opened", err)
		}
		if len(sleeps) != 3 || sleeps[0] != 2000*time.Millisecond || sleeps[1] != 3000*time.Millisecond || sleeps[2] != 3000*time.Millisecond {
			t.Fatalf("sleeps = %v, want [2000ms 3000ms 3000ms]", sleeps)
		}
		if transport.RequestCount() != 3 {
			t.Fatalf("transport attempts = %d, want 3", transport.RequestCount())
		}
	})
}

func TestClientPoliciesAndEffectiveSettings(t *testing.T) {
	newPolicyClient := func(t *testing.T, transport Transport, nodes []ProxyNode, policies *PoliciesConfig) *SpiderProxy {
		t.Helper()
		return newTestClient(t, transport, nodes, map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		}, func(o *Options) {
			o.Policies = policies
		})
	}
	regionalNodes := []ProxyNode{
		{ID: "a", Region: strPtr("us-east-1"), Endpoint: "https://a.gateway.test", Enabled: true, Weight: 100},
		{ID: "b", Region: strPtr("us-west-2"), Endpoint: "https://b.gateway.test", Enabled: true, Weight: 100},
	}
	basePolicies := func() *PoliciesConfig {
		return &PoliciesConfig{
			Version: 1,
			Defaults: &PolicyDefaultsInput{
				Strategy:   StrategyAuto,
				TimeoutMs:  intPtr(15000),
				MaxRetries: intPtr(1),
			},
			Policies: []PolicyEntry{
				{Domain: "example.com", Match: "suffix", Strategy: StrategyRoundRobin, TimeoutMs: intPtr(5000), MaxRetries: intPtr(2), PreferredRegions: []string{"us-west-2"}},
				{Domain: "api.example.org", Match: "exact", Strategy: StrategyLowestLatency, TimeoutMs: intPtr(9000), MaxRetries: intPtr(0)},
				{Domain: "rr.example.org", Match: "exact", Strategy: StrategyRoundRobin, TimeoutMs: intPtr(6000), MaxRetries: intPtr(1)},
			},
		}
	}

	t.Run("suffix-policy-overrides-timeout-retries-strategy-and-regions", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_p1"), nil
		}}
		client := newPolicyClient(t, transport, regionalNodes, basePolicies())
		_, err := client.Get(context.Background(), "https://sub.example.com/path")
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		requests := transport.Requests()
		if len(requests) != 3 {
			t.Fatalf("attempts = %d, want 3 (1 + policy maxRetries 2)", len(requests))
		}
		if requests[0].NodeID != "b" {
			t.Fatalf("preferred region us-west-2 not applied, first node = %s", requests[0].NodeID)
		}
		for _, req := range requests {
			if timeout := payloadTimeoutMs(t, req); timeout != 5000 {
				t.Fatalf("payload timeoutMs = %d, want policy 5000", timeout)
			}
		}
	})

	t.Run("exact-policy-zero-retries-and-timeout", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_p2"), nil
		}}
		client := newPolicyClient(t, transport, regionalNodes, basePolicies())
		_, err := client.Get(context.Background(), "https://api.example.org:8443/v1")
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		requests := transport.Requests()
		if len(requests) != 1 {
			t.Fatalf("attempts = %d, want 1 (policy maxRetries 0)", len(requests))
		}
		if timeout := payloadTimeoutMs(t, requests[0]); timeout != 9000 {
			t.Fatalf("payload timeoutMs = %d, want policy 9000", timeout)
		}
		if requests[0].NodeID != "a" {
			t.Fatalf("lowest_latency without samples must pick highest weight then smaller id, got %s", requests[0].NodeID)
		}
		// Hostname normalisation: uppercase + trailing dot still matches the exact policy.
		if _, err := client.Get(context.Background(), "http://API.EXAMPLE.ORG./x"); !errors.Is(err, ErrUpstream) {
			t.Fatalf("normalised exact match err = %v", err)
		}
		second := transport.Requests()
		if len(second) != 2 || payloadTimeoutMs(t, second[1]) != 9000 {
			t.Fatalf("normalised hostname did not match exact policy: %d", len(second))
		}
	})

	t.Run("no-match-uses-policy-defaults", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_p3"), nil
		}}
		client := newPolicyClient(t, transport, regionalNodes, basePolicies())
		_, err := client.Get(context.Background(), "https://unmatched.org/")
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		requests := transport.Requests()
		if len(requests) != 2 {
			t.Fatalf("attempts = %d, want 2 (1 + default maxRetries 1)", len(requests))
		}
		if got := nodeSequence(requests); !equalStrings(got, []string{"a", "b"}) {
			t.Fatalf("node sequence = %v, want [a b]", got)
		}
		for _, req := range requests {
			if timeout := payloadTimeoutMs(t, req); timeout != 15000 {
				t.Fatalf("payload timeoutMs = %d, want default 15000", timeout)
			}
		}
		// No matched policy -> no preferredRegions -> both nodes eligible.
		resolved := client.Resolved()
		if resolved.PolicyDefaults.TimeoutMs != 15000 || resolved.PolicyDefaults.MaxRetries != 1 || resolved.PolicyDefaults.Strategy != StrategyAuto || resolved.PolicyDefaults.Affinity {
			t.Fatalf("policyDefaults = %+v", resolved.PolicyDefaults)
		}
	})

	t.Run("request-overrides-beat-policy", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_p4"), nil
		}}
		client := newPolicyClient(t, transport, regionalNodes, basePolicies())
		_, err := client.Get(context.Background(), "https://api.example.org/", WithTimeoutMs(3000), WithMaxRetries(2))
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		requests := transport.Requests()
		if len(requests) != 3 {
			t.Fatalf("attempts = %d, want 3 (request maxRetries 2 overrides policy 0)", len(requests))
		}
		if timeout := payloadTimeoutMs(t, requests[0]); timeout != 3000 {
			t.Fatalf("payload timeoutMs = %d, want request 3000", timeout)
		}
		// Zero request maxRetries wins over the suffix policy's 2.
		transport2 := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_p5"), nil
		}}
		client2 := newPolicyClient(t, transport2, regionalNodes, basePolicies())
		if _, err := client2.Get(context.Background(), "https://sub.example.com/", WithMaxRetries(0)); !errors.Is(err, ErrUpstream) {
			t.Fatalf("err = %v", err)
		}
		if len(transport2.Requests()) != 1 {
			t.Fatalf("request maxRetries 0 not honoured: %d attempts", len(transport2.Requests()))
		}
	})

	t.Run("strategy-override-and-round-robin", func(t *testing.T) {
		transport := &scriptedTransport{}
		rngValue := 0.99
		client := newTestClient(t, transport, regionalNodes, map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		}, func(o *Options) {
			o.Policies = basePolicies()
			o.RNG = func() float64 { return rngValue }
		})
		if _, err := client.Get(context.Background(), "https://rr.example.org/1"); err != nil {
			t.Fatalf("rr 1: %v", err)
		}
		if _, err := client.Get(context.Background(), "https://rr.example.org/2"); err != nil {
			t.Fatalf("rr 2: %v", err)
		}
		// Policy strategy round_robin rotates a -> b (client default auto would always pick a).
		if got := nodeSequence(transport.Requests()); !equalStrings(got, []string{"a", "b"}) {
			t.Fatalf("round_robin sequence = %v, want [a b]", got)
		}
		// Request strategy override random with rng 0.99 picks index floor(.99*2)=1 -> b.
		if _, err := client.Get(context.Background(), "https://rr.example.org/3", WithStrategy(StrategyRandom)); err != nil {
			t.Fatalf("random override: %v", err)
		}
		// Next request returns to the policy strategy: cursor 2 % 2 = 0 -> a.
		if _, err := client.Get(context.Background(), "https://rr.example.org/4"); err != nil {
			t.Fatalf("rr 4: %v", err)
		}
		if got := nodeSequence(transport.Requests()); !equalStrings(got, []string{"a", "b", "b", "a"}) {
			t.Fatalf("node sequence = %v, want [a b b a]", got)
		}
	})
}

func TestClientPreferredRegionsAndStrictRegion(t *testing.T) {
	t.Run("region-filter-and-empty-region", func(t *testing.T) {
		nodes := []ProxyNode{
			{ID: "a", Region: strPtr("us-east-1"), Endpoint: "https://a.gateway.test", Enabled: true, Weight: 100},
			{ID: "b", Region: strPtr("us-west-2"), Endpoint: "https://b.gateway.test", Enabled: true, Weight: 100},
			{ID: "c", Region: strPtr("us-east-1"), Endpoint: "https://c.gateway.test", Enabled: false, Weight: 100},
			{ID: "d", Endpoint: "https://d.gateway.test", Enabled: true, Weight: 100},
		}
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, nodes, nil)
		if _, err := client.Get(context.Background(), "https://example.com/", WithRegion("us-east-1")); err != nil {
			t.Fatalf("us-east-1: %v", err)
		}
		if reqs := transport.Requests(); len(reqs) != 1 || reqs[0].NodeID != "a" {
			t.Fatalf("region selection = %v", nodeSequence(reqs))
		}
		before := transport.RequestCount()
		_, err := client.Get(context.Background(), "https://example.com/", WithRegion("eu-central-1"))
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("empty region err = %v, want ErrNoHealthyNodes", err)
		}
		if transport.RequestCount() != before {
			t.Fatal("empty region must not call the transport (no bypass)")
		}
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeNoHealthyNodes || proxyErr.HTTPStatus != 503 {
			t.Fatalf("no healthy nodes error = %+v", proxyErr)
		}
	})

	t.Run("preferred-regions-policy-fallback-when-preferred-open", func(t *testing.T) {
		nodes := []ProxyNode{
			{ID: "a", Region: strPtr("us-east-1"), Endpoint: "https://a.gateway.test", Enabled: true, Weight: 100},
			{ID: "b", Region: strPtr("us-west-2"), Endpoint: "https://b.gateway.test", Enabled: true, Weight: 100},
		}
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if req.NodeID == "b" {
				return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_pr"), nil
			}
			return okTarget("from-a", nil), nil
		}}
		client := newTestClient(t, transport, nodes, map[string]any{
			"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
			"scheduler": map[string]any{"minSamples": 1, "openAfterConsecutiveFailures": 1, "cooldownMs": 60000},
		}, func(o *Options) {
			o.Policies = &PoliciesConfig{
				Version:  1,
				Defaults: &PolicyDefaultsInput{Strategy: StrategyAuto, TimeoutMs: intPtr(10000), MaxRetries: intPtr(1)},
				Policies: []PolicyEntry{{Domain: "example.com", PreferredRegions: []string{"us-west-2"}}},
			}
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if resp.NodeID != "a" || resp.Text() != "from-a" {
			t.Fatalf("resp = %+v", resp)
		}
		if got := nodeSequence(transport.Requests()); !equalStrings(got, []string{"b", "a"}) {
			t.Fatalf("node sequence = %v, want [b a] (preferred b failed then fell back to a)", got)
		}
	})

	t.Run("region-only-node-open-returns-no-healthy-nodes-on-retry", func(t *testing.T) {
		nodes := []ProxyNode{
			{ID: "a", Region: strPtr("us-east-1"), Endpoint: "https://a.gateway.test", Enabled: true, Weight: 100},
			{ID: "b", Region: strPtr("eu-central-1"), Endpoint: "https://b.gateway.test", Enabled: true, Weight: 100},
		}
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_r"), nil
		}}
		client := newTestClient(t, transport, nodes, map[string]any{
			"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
			"scheduler": map[string]any{"minSamples": 1, "openAfterConsecutiveFailures": 1, "cooldownMs": 60000},
		})
		_, err := client.Get(context.Background(), "https://example.com/", WithRegion("eu-central-1"))
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v, want ErrNoHealthyNodes after region node opened", err)
		}
		if transport.RequestCount() != 1 {
			t.Fatalf("transport calls = %d, want 1", transport.RequestCount())
		}
	})
}

func TestClientSessionAffinityAndRemap(t *testing.T) {
	affinityPolicies := func(affinity bool) *PoliciesConfig {
		defaults := &PolicyDefaultsInput{Strategy: StrategyRoundRobin}
		if affinity {
			defaults.Affinity = boolPtr(true)
		} else {
			defaults.Affinity = boolPtr(false)
		}
		return &PoliciesConfig{
			Version:  1,
			Defaults: defaults,
			Policies: []PolicyEntry{{Domain: "example.com", Match: "suffix"}},
		}
	}
	affinityExtra := func() map[string]any {
		return map[string]any{
			"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
			"scheduler": map[string]any{"minSamples": 1, "openAfterConsecutiveFailures": 1, "cooldownMs": 60000, "recoverySuccesses": 1},
		}
	}
	nodes := testNodes("c", "a", "b") // deliberately unsorted; candidates sort by id -> [a b c]

	t.Run("affinity-pins-session", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, nodes, affinityExtra(), func(o *Options) {
			o.Policies = affinityPolicies(true)
		})
		bucket := AffinityBucket("sess-1", "example.com", 1, 3)
		expected := []string{"a", "b", "c"}[bucket]
		for i := 0; i < 3; i++ {
			if _, err := client.Get(context.Background(), "https://example.com/"+strconv.Itoa(i), WithSessionKey("sess-1")); err != nil {
				t.Fatalf("Get %d: %v", i, err)
			}
		}
		got := nodeSequence(transport.Requests())
		if !equalStrings(got, []string{expected, expected, expected}) {
			t.Fatalf("affinity sequence = %v, want all %s", got, expected)
		}
	})

	t.Run("affinity-remaps-when-mapped-node-opens", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if req.NodeID == "a" {
				return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_aff"), nil
			}
			return okTarget("remapped", nil), nil
		}}
		client := newTestClient(t, transport, nodes, affinityExtra(), func(o *Options) {
			o.Policies = affinityPolicies(true)
		})
		// buckets for 3 candidates: sess-1/example.com/1 -> 0 -> node a.
		if bucket := AffinityBucket("sess-1", "example.com", 1, 3); bucket != 0 {
			t.Skipf("vector bucket changed: %d", bucket)
		}
		expectedRemap := []string{"b", "c"}[AffinityBucket("sess-1", "example.com", 1, 2)]

		resp, err := client.Get(context.Background(), "https://example.com/", WithSessionKey("sess-1"))
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if resp.NodeID != expectedRemap || resp.Text() != "remapped" {
			t.Fatalf("remap resp = %+v, want node %s", resp, expectedRemap)
		}
		// a opened after the failure; later requests remap consistently (hostname normalised too).
		if _, err := client.Get(context.Background(), "https://EXAMPLE.COM./x", WithSessionKey("sess-1")); err != nil {
			t.Fatalf("second Get: %v", err)
		}
		got := nodeSequence(transport.Requests())
		if !equalStrings(got, []string{"a", expectedRemap, expectedRemap}) {
			t.Fatalf("node sequence = %v, want [a %s %s]", got, expectedRemap, expectedRemap)
		}
		health := client.Health()
		var nodeA NodeHealth
		for _, h := range health {
			if h.NodeID == "a" {
				nodeA = h
			}
		}
		if nodeA.State != StateOpen {
			t.Fatalf("node a state = %s, want open", nodeA.State)
		}
	})

	t.Run("no-session-key-uses-strategy", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a", "b"), affinityExtra(), func(o *Options) {
			o.Policies = affinityPolicies(true)
		})
		for i := 0; i < 2; i++ {
			if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
				t.Fatalf("Get: %v", err)
			}
		}
		if got := nodeSequence(transport.Requests()); !equalStrings(got, []string{"a", "b"}) {
			t.Fatalf("round_robin without session key = %v, want [a b]", got)
		}
	})

	t.Run("affinity-disabled-policy-rotates", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a", "b"), affinityExtra(), func(o *Options) {
			o.Policies = affinityPolicies(false)
		})
		for i := 0; i < 2; i++ {
			if _, err := client.Get(context.Background(), "https://example.com/", WithSessionKey("sess-1")); err != nil {
				t.Fatalf("Get: %v", err)
			}
		}
		if got := nodeSequence(transport.Requests()); !equalStrings(got, []string{"a", "b"}) {
			t.Fatalf("affinity false sequence = %v, want [a b]", got)
		}
	})
}

func TestClientHealthUpdatesAndCircuitBreaker(t *testing.T) {
	clock := &fakeClock{now: 1000}
	responses := []*TransportResponse{}
	advances := []int64{}
	var mu sync.Mutex
	transport := &scriptedTransport{}
	transport.handler = func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		advance := advances[index]
		clock.Advance(time.Duration(advance) * time.Millisecond)
		response := responses[index]
		if response == nil {
			return nil, errors.New("script exhausted")
		}
		return response, nil
	}
	schedulerCfg := map[string]any{
		"minSamples":                   2,
		"cooldownMs":                   1000,
		"openAfterConsecutiveFailures": 2,
		"recoverySuccesses":            1,
		"failureThreshold":             0.5,
	}
	extra := map[string]any{
		"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
		"scheduler": schedulerCfg,
	}
	client := newTestClient(t, transport, testNodes("a"), extra, func(o *Options) {
		o.Clock = clock.Now
		o.Sleeper = func(time.Duration) {}
	})
	nodeHealth := func() NodeHealth { return client.Health()[0] }

	// 1. Success 100ms -> latency EWMA 100.
	responses = append(responses, okTarget("ok", nil))
	advances = append(advances, 100)
	if _, err := client.Get(context.Background(), "https://example.com/1"); err != nil {
		t.Fatalf("request 1: %v", err)
	}
	h := nodeHealth()
	if h.Requests != 1 || h.Successes != 1 || h.Failures != 0 || h.LatencyEwmaMs != 100 || h.State != StateHealthy || h.SuccessRate != 1 {
		t.Fatalf("health after request 1 = %+v", h)
	}
	if h.LastSuccessAt == nil || *h.LastSuccessAt != clock.Now() || h.LastFailureAt != nil || h.CooldownUntil != nil {
		t.Fatalf("health timestamps = %+v", h)
	}

	// 2. Success 300ms -> EWMA = 0.8*100 + 0.2*300 = 140.
	responses = append(responses, okTarget("ok", nil))
	advances = append(advances, 300)
	if _, err := client.Get(context.Background(), "https://example.com/2"); err != nil {
		t.Fatalf("request 2: %v", err)
	}
	h = nodeHealth()
	if h.Requests != 2 || h.Successes != 2 || h.LatencyEwmaMs != 140 || h.ConsecutiveSuccesses != 2 {
		t.Fatalf("health after request 2 = %+v", h)
	}

	// 3. Retryable target 503 (retry disabled by maxAttempts 1) -> failure recorded, still healthy.
	responses = append(responses, targetResponseWithStatus(503, "unavailable"))
	advances = append(advances, 10)
	resp, err := client.Get(context.Background(), "https://example.com/3")
	if err != nil || resp.StatusCode != 503 {
		t.Fatalf("request 3: resp=%v err=%v", resp, err)
	}
	h = nodeHealth()
	if h.Requests != 3 || h.Failures != 1 || h.ConsecutiveFailures != 1 || h.State != StateHealthy || h.LatencyEwmaMs != 140 {
		t.Fatalf("health after request 3 = %+v", h)
	}
	if h.LastFailureAt == nil || *h.LastFailureAt != clock.Now() {
		t.Fatalf("lastFailureAt = %v, clock=%d", h.LastFailureAt, clock.Now())
	}

	// 4. Second consecutive failure opens the circuit at now+cooldownMs.
	responses = append(responses, targetResponseWithStatus(503, "unavailable"))
	advances = append(advances, 10)
	resp, err = client.Get(context.Background(), "https://example.com/4")
	if err != nil || resp.StatusCode != 503 {
		t.Fatalf("request 4: resp=%v err=%v", resp, err)
	}
	openedAt := clock.Now()
	h = nodeHealth()
	if h.State != StateOpen || h.ConsecutiveFailures != 2 || h.Failures != 2 || h.CooldownUntil == nil || *h.CooldownUntil != openedAt+1000 {
		t.Fatalf("health after request 4 = %+v, openedAt=%d", h, openedAt)
	}
	if h.SuccessRate != 0.5 {
		t.Fatalf("successRate = %v, want 0.5", h.SuccessRate)
	}

	// 5. While open, requests fail with ErrNoHealthyNodes without touching the transport.
	callsBefore := transport.RequestCount()
	_, err = client.Get(context.Background(), "https://example.com/5")
	if !errors.Is(err, ErrNoHealthyNodes) {
		t.Fatalf("open circuit err = %v, want ErrNoHealthyNodes", err)
	}
	if transport.RequestCount() != callsBefore {
		t.Fatal("open circuit must not call the transport")
	}

	// 6. At cooldown the circuit half-opens; a successful probe closes it.
	clock.Set(openedAt + 1000)
	responses = append(responses, okTarget("recovered", nil))
	advances = append(advances, 50)
	resp, err = client.Get(context.Background(), "https://example.com/6")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("request 6: resp=%v err=%v", resp, err)
	}
	h = nodeHealth()
	if h.State != StateHealthy || h.CooldownUntil != nil || h.Requests != 5 || h.Successes != 3 || h.Failures != 2 {
		t.Fatalf("health after recovery = %+v", h)
	}

	// 7. Two more failures re-open; then a failing half-open probe re-opens again.
	responses = append(responses, targetResponseWithStatus(503, "x"))
	advances = append(advances, 5)
	if _, err := client.Get(context.Background(), "https://example.com/7"); err != nil {
		t.Fatalf("request 7: %v", err)
	}
	responses = append(responses, targetResponseWithStatus(503, "x"))
	advances = append(advances, 5)
	if _, err := client.Get(context.Background(), "https://example.com/8"); err != nil {
		t.Fatalf("request 8: %v", err)
	}
	openedAt = clock.Now()
	h = nodeHealth()
	if h.State != StateOpen || h.CooldownUntil == nil || *h.CooldownUntil != openedAt+1000 {
		t.Fatalf("re-opened health = %+v", h)
	}
	clock.Set(openedAt + 1000)
	responses = append(responses, targetResponseWithStatus(503, "probe failed"))
	advances = append(advances, 7)
	resp, err = client.Get(context.Background(), "https://example.com/9")
	if err != nil || resp.StatusCode != 503 {
		t.Fatalf("request 9: resp=%v err=%v", resp, err)
	}
	probeFailAt := clock.Now()
	h = nodeHealth()
	if h.State != StateOpen || h.CooldownUntil == nil || *h.CooldownUntil != probeFailAt+1000 {
		t.Fatalf("half-open failure health = %+v, want open@%d", h, probeFailAt+1000)
	}

	// 8. A half-open gateway error probe also re-opens the circuit.
	clock.Set(probeFailAt + 1000)
	responses = append(responses, gatewayErrorResponse(CodeTargetTimeout, "target slow", "req_to"))
	advances = append(advances, 5)
	_, err = client.Get(context.Background(), "https://example.com/10")
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("request 10 err = %v", err)
	}
	gatewayFailAt := clock.Now()
	h = nodeHealth()
	if h.State != StateOpen || h.CooldownUntil == nil || *h.CooldownUntil != gatewayFailAt+1000 {
		t.Fatalf("half-open gateway failure health = %+v", h)
	}

	// Non-retryable target statuses (404) count as successes for health.
	clock.Set(gatewayFailAt + 1000)
	responses = append(responses, targetResponseWithStatus(404, "missing"))
	advances = append(advances, 20)
	if _, err := client.Get(context.Background(), "https://example.com/11"); err != nil {
		t.Fatalf("request 11: %v", err)
	}
	h = nodeHealth()
	if h.State != StateHealthy || h.Successes != 4 {
		t.Fatalf("404 should record success: %+v", h)
	}
}

func TestClientNoHealthyNodesNeverBypasses(t *testing.T) {
	t.Run("disabled-nodes", func(t *testing.T) {
		transport := &scriptedTransport{}
		nodes := []ProxyNode{
			{ID: "a", Endpoint: "https://a.gateway.test", Enabled: false, Weight: 100},
			{ID: "b", Endpoint: "https://b.gateway.test", Enabled: false, Weight: 100},
		}
		client := newTestClient(t, transport, nodes, nil)
		_, err := client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v, want ErrNoHealthyNodes", err)
		}
		if transport.RequestCount() != 0 {
			t.Fatalf("transport calls = %d, want 0", transport.RequestCount())
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Failures != 1 || stats.Attempts != 0 || stats.GatewayErrors != 0 || stats.TargetErrors != 0 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("zero-weight-nodes", func(t *testing.T) {
		transport := &scriptedTransport{}
		nodes := []ProxyNode{{ID: "a", Endpoint: "https://a.gateway.test", Enabled: true, Weight: 0}}
		client := newTestClient(t, transport, nodes, nil)
		if _, err := client.Get(context.Background(), "https://example.com/"); !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v", err)
		}
		if transport.RequestCount() != 0 {
			t.Fatal("zero-weight node must not be used")
		}
	})

	t.Run("no-nodes-configured", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, nil, nil)
		if _, err := client.Get(context.Background(), "https://example.com/"); !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v", err)
		}
		if transport.RequestCount() != 0 {
			t.Fatal("no nodes must not call the transport")
		}
		if health := client.Health(); len(health) != 0 {
			t.Fatalf("health = %+v", health)
		}
	})

	t.Run("single-node-opens-during-retry", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_s"), nil
		}}
		client := newTestClient(t, transport, testNodes("a"), map[string]any{
			"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
			"scheduler": map[string]any{"minSamples": 1, "openAfterConsecutiveFailures": 1, "cooldownMs": 60000},
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("err = %v, want ErrNoHealthyNodes (no bypass)", err)
		}
		if transport.RequestCount() != 1 {
			t.Fatalf("transport calls = %d, want 1", transport.RequestCount())
		}
	})

	t.Run("all-nodes-open", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "connect", "req_all"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry":     map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 2},
			"scheduler": map[string]any{"minSamples": 1, "openAfterConsecutiveFailures": 1, "cooldownMs": 60000},
		})
		// First request opens a and b while retrying; the final attempt returns its gateway error.
		_, err := client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("first request err = %v, want last gateway error", err)
		}
		calls := transport.RequestCount()
		if calls != 2 {
			t.Fatalf("first request attempts = %d, want 2", calls)
		}
		for _, h := range client.Health() {
			if h.State != StateOpen {
				t.Fatalf("node %s state = %s, want open", h.NodeID, h.State)
			}
		}
		_, err = client.Get(context.Background(), "https://example.com/")
		if !errors.Is(err, ErrNoHealthyNodes) {
			t.Fatalf("second request err = %v", err)
		}
		if transport.RequestCount() != calls {
			t.Fatal("all-open nodes must not call the transport")
		}
	})
}

type recordingLogger struct {
	mu      sync.Mutex
	entries []loggedEntry
}

type loggedEntry struct {
	message string
	fields  []any
}

func (l *recordingLogger) add(level, message string, fields ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, loggedEntry{message: level + ":" + message, fields: append([]any{level}, fields...)})
}

func (l *recordingLogger) Debug(msg string, fields ...any) { l.add("debug", msg, fields...) }
func (l *recordingLogger) Info(msg string, fields ...any)  { l.add("info", msg, fields...) }
func (l *recordingLogger) Warn(msg string, fields ...any)  { l.add("warn", msg, fields...) }
func (l *recordingLogger) Error(msg string, fields ...any) { l.add("error", msg, fields...) }

type recordingMetrics struct {
	mu     sync.Mutex
	events []ProxyMetricEvent
}

func (m *recordingMetrics) Record(event ProxyMetricEvent) {
	m.mu.Lock()
	m.events = append(m.events, event)
	m.mu.Unlock()
}

type panicMetrics struct{}

func (panicMetrics) Record(ProxyMetricEvent) { panic("metrics must never break requests") }

func TestClientLoggerMetricsClockRNGAndEnv(t *testing.T) {
	t.Run("custom-logger-metrics-clock-rng-sleeper", func(t *testing.T) {
		logger := &recordingLogger{}
		metrics := &recordingMetrics{}
		var sleeps []time.Duration
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "secret-y", "key-x", 1700000000000)
			if index == 0 {
				return gatewayErrorResponse(CodeTargetTimeout, "slow", "req_l1"), nil
			}
			return okTarget("done", nil), nil
		}}
		nodes := []ProxyNode{
			{ID: "a", Endpoint: "https://a.gateway.test", Enabled: true, Weight: 1},
			{ID: "b", Endpoint: "https://b.gateway.test", Enabled: true, Weight: 3},
		}
		client := newTestClient(t, transport, nodes, map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 100, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.KeyID = "key-x"
			o.Secret = "secret-y"
			o.Strategy = StrategyWeightedRandom
			o.Clock = func() int64 { return 1700000000000 }
			o.RNG = func() float64 { return 0.9 }
			o.Logger = logger
			o.Metrics = metrics
			o.Sleeper = func(d time.Duration) { sleeps = append(sleeps, d) }
		})
		resp, err := client.Get(context.Background(), "https://example.com/",
			WithHeader("Cookie", "cookie-secret"),
			WithHeader("Authorization", "Bearer token"),
		)
		if err != nil || resp.StatusCode != 200 || resp.NodeID != "a" {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		// Weighted random: a=1,b=3,total=4, rng .9 -> target 3.6 -> b. Retry excludes b -> a.
		requests := transport.Requests()
		if got := nodeSequence(requests); !equalStrings(got, []string{"b", "a"}) {
			t.Fatalf("weighted_random node sequence = %v, want [b a]", got)
		}
		if len(sleeps) != 1 || sleeps[0] != 100*time.Millisecond {
			t.Fatalf("sleeps = %v, want [100ms]", sleeps)
		}
		// Logger received lifecycle events and never secrets, cookies or sensitive headers.
		logger.mu.Lock()
		entries := append([]loggedEntry(nil), logger.entries...)
		logger.mu.Unlock()
		messages := map[string]bool{}
		for _, entry := range entries {
			messages[entry.message] = true
			for _, field := range entry.fields {
				text := toText(field)
				for _, forbidden := range []string{"secret-y", "cookie-secret", "Bearer token"} {
					if strings.Contains(text, forbidden) {
						t.Fatalf("logger leaked sensitive value %q in %s: %v", forbidden, entry.message, entry.fields)
					}
				}
			}
		}
		for _, want := range []string{"debug:proxy gateway error", "debug:proxy retry scheduled", "debug:proxy target response"} {
			if !messages[want] {
				t.Fatalf("logger missing %q; got %v", want, messages)
			}
		}
		// Metrics lifecycle events in order.
		metrics.mu.Lock()
		events := append([]ProxyMetricEvent(nil), metrics.events...)
		metrics.mu.Unlock()
		var types []string
		for _, event := range events {
			types = append(types, event.Type+":"+event.Outcome)
		}
		expected := []string{"attempt:", "attempt_result:gateway_error", "attempt:", "attempt_result:target_status", "request:success"}
		if !equalStrings(types, expected) {
			t.Fatalf("metric events = %v, want %v", types, expected)
		}
		last := events[len(events)-1]
		if last.Method != "GET" || last.Attempts != 2 || last.StatusCode != 200 || last.NodeID != "a" || last.Outcome != "success" {
			t.Fatalf("final metric = %+v", last)
		}
		if events[1].ErrorCode != CodeTargetTimeout || events[1].NodeID != "b" || events[3].StatusCode != 200 || events[3].NodeID != "a" {
			t.Fatalf("attempt_result metrics = %+v", events)
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Successes != 1 || stats.Failures != 0 || stats.Attempts != 2 || stats.Retries != 1 || stats.GatewayErrors != 1 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("nil-logger-and-panicking-metrics-are-safe", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a"), nil, func(o *Options) {
			o.Logger = nil
			o.Metrics = panicMetrics{}
		})
		if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("request with panicking metrics failed: %v", err)
		}
	})

	t.Run("env-secret-resolution", func(t *testing.T) {
		t.Setenv("CUSTOM_SPIDER_SECRET", "env-secret-value")
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "env-secret-value", "env-key", 0)
			return okTarget("ok", nil), nil
		}}
		client, err := NewSpiderProxy(Options{
			Config: map[string]any{
				"version": 1,
				"auth":    map[string]any{"keyId": "env-key", "secretEnv": "CUSTOM_SPIDER_SECRET"},
				"retry":   map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0},
			},
			Nodes:     testNodes("a"),
			Transport: transport,
			Clock:     func() int64 { return 0 },
		})
		if err != nil {
			t.Fatalf("NewSpiderProxy env: %v", err)
		}
		if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get: %v", err)
		}

		// Options.Env map overrides the process environment.
		transportMap := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "map-secret", "env-key", 0)
			return okTarget("ok", nil), nil
		}}
		clientMap, err := NewSpiderProxy(Options{
			Config: map[string]any{
				"version": 1,
				"auth":    map[string]any{"keyId": "env-key", "secretEnv": "CUSTOM_SPIDER_SECRET"},
				"retry":   map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0},
			},
			Nodes:     testNodes("a"),
			Transport: transportMap,
			Env:       map[string]string{"CUSTOM_SPIDER_SECRET": "map-secret"},
			Clock:     func() int64 { return 0 },
		})
		if err != nil {
			t.Fatalf("NewSpiderProxy map env: %v", err)
		}
		if _, err := clientMap.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get map env: %v", err)
		}

		// Options.Secret overrides the environment.
		transportOpt := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "opt-secret", "env-key", 0)
			return okTarget("ok", nil), nil
		}}
		clientOpt, err := NewSpiderProxy(Options{
			Config: map[string]any{
				"version": 1,
				"auth":    map[string]any{"keyId": "env-key", "secretEnv": "CUSTOM_SPIDER_SECRET"},
				"retry":   map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0},
			},
			Nodes:     testNodes("a"),
			Secret:    "opt-secret",
			Transport: transportOpt,
			Clock:     func() int64 { return 0 },
		})
		if err != nil {
			t.Fatalf("NewSpiderProxy opt secret: %v", err)
		}
		if _, err := clientOpt.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get opt secret: %v", err)
		}
	})

	t.Run("default-env-and-literal-secret", func(t *testing.T) {
		t.Setenv("SPIDER_PROXY_SECRET", "default-env-secret")
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "default-env-secret", "default-env-key", 0)
			return okTarget("ok", nil), nil
		}}
		client, err := NewSpiderProxy(Options{
			Config:    map[string]any{"version": 1, "auth": map[string]any{"keyId": "default-env-key"}, "retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0}},
			Nodes:     testNodes("a"),
			Transport: transport,
			Clock:     func() int64 { return 0 },
		})
		if err != nil {
			t.Fatalf("NewSpiderProxy default env: %v", err)
		}
		if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get default env: %v", err)
		}

		transportLiteral := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "literal-secret", "literal-key", 0)
			return okTarget("ok", nil), nil
		}}
		t.Setenv("SPIDER_PROXY_SECRET", "should-not-be-used")
		clientLiteral, err := NewSpiderProxy(Options{
			Config:    map[string]any{"version": 1, "auth": map[string]any{"keyId": "literal-key", "secret": "literal-secret"}, "retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0}},
			Nodes:     testNodes("a"),
			Transport: transportLiteral,
			Clock:     func() int64 { return 0 },
		})
		if err != nil {
			t.Fatalf("NewSpiderProxy literal: %v", err)
		}
		if _, err := clientLiteral.Get(context.Background(), "https://example.com/"); err != nil {
			t.Fatalf("Get literal: %v", err)
		}
	})
}

func toText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	default:
		data, _ := json.Marshal(value)
		return string(data)
	}
}

func TestClientConfigAccessorsNodesHealthAndStats(t *testing.T) {
	transport := &scriptedTransport{}
	client := newTestClient(t, transport, []ProxyNode{
		testNode("a", "https://a.gateway.test"),
		{ID: "b", Endpoint: "https://b.gateway.test", Enabled: false, Weight: 50, Region: strPtr("us-west-2")},
	}, nil, func(o *Options) {
		o.Strategy = StrategyRoundRobin
		o.TimeoutMs = 12345
		o.MaxRetries = intPtr(4)
		o.Strict = boolPtr(false)
		o.KeyID = "override-key"
		o.Policies = &PoliciesConfig{
			Version:  1,
			Policies: []PolicyEntry{{Domain: "example.com", Match: "suffix"}},
		}
	})
	cfg := client.Config()
	if cfg.Client.Strategy != StrategyRoundRobin || cfg.Client.TimeoutMs != 12345 || cfg.Client.MaxRetries != 4 || cfg.Client.Strict {
		t.Fatalf("client overrides not applied: %+v", cfg.Client)
	}
	if cfg.Auth.KeyID != "override-key" {
		t.Fatalf("keyId override = %q", cfg.Auth.KeyID)
	}
	if cfg.Retry.Jitter {
		t.Fatalf("retry config = %+v", cfg.Retry)
	}
	resolved := client.Resolved()
	if resolved.PolicyDefaults.Strategy != StrategyRoundRobin || resolved.PolicyDefaults.TimeoutMs != 12345 || resolved.PolicyDefaults.MaxRetries != 4 || resolved.PolicyDefaults.Affinity {
		t.Fatalf("policy defaults resolved against overridden client = %+v", resolved.PolicyDefaults)
	}
	if len(resolved.Policies) != 1 || resolved.Policies[0].TimeoutMs != 12345 || resolved.Policies[0].MaxRetries != 4 {
		t.Fatalf("resolved policies = %+v", resolved.Policies)
	}
	if resolved.ResolvedSecret != "test-secret" {
		t.Fatalf("resolved secret = %q", resolved.ResolvedSecret)
	}

	nodes := client.Nodes()
	if len(nodes) != 2 || nodes[0].ID != "a" || !nodes[0].Enabled || nodes[0].Weight != 100 || nodes[0].Region != nil {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[1].ID != "b" || nodes[1].Enabled || nodes[1].Weight != 50 || nodes[1].Region == nil || *nodes[1].Region != "us-west-2" {
		t.Fatalf("node b = %+v", nodes[1])
	}
	nodes[0].ID = "mutated"
	if client.Nodes()[0].ID != "a" {
		t.Fatal("Nodes() must return copies")
	}

	health := client.Health()
	if len(health) != 2 || health[0].NodeID != "a" || health[0].State != StateHealthy || health[1].NodeID != "b" || health[1].State != StateDisabled {
		t.Fatalf("initial health = %+v", health)
	}
	if health[0].CooldownUntil != nil || health[0].LastSuccessAt != nil || health[0].LastFailureAt != nil || health[0].SuccessRate != 0 {
		t.Fatalf("initial health snapshot = %+v", health[0])
	}
	snapshotJSON := marshalToAny(t, health[0]).(map[string]any)
	for _, key := range []string{"nodeId", "requests", "successes", "failures", "latencyEwmaMs", "successRate", "consecutiveFailures", "consecutiveSuccesses", "state", "cooldownUntil", "lastSuccessAt", "lastFailureAt"} {
		if _, ok := snapshotJSON[key]; !ok {
			t.Fatalf("health snapshot JSON missing key %q: %v", key, snapshotJSON)
		}
	}
	if snapshotJSON["cooldownUntil"] != nil || snapshotJSON["nodeId"] != "a" || snapshotJSON["state"] != "healthy" {
		t.Fatalf("health snapshot JSON values = %v", snapshotJSON)
	}

	stats := client.Stats()
	if stats != (ProxyStats{}) {
		t.Fatalf("initial stats = %+v", stats)
	}
	statsJSON := marshalToAny(t, stats).(map[string]any)
	for _, key := range []string{"requests", "successes", "failures", "retries", "attempts", "gatewayErrors", "targetErrors"} {
		if _, ok := statsJSON[key]; !ok {
			t.Fatalf("stats JSON missing key %q: %v", key, statsJSON)
		}
	}
	// Mutating the returned stats copy does not affect the client.
	stats.Requests = 99
	if client.Stats().Requests != 0 {
		t.Fatal("Stats() must return a copy")
	}
	if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if client.Stats().Requests != 1 || client.Stats().Successes != 1 || client.Stats().Attempts != 1 {
		t.Fatalf("stats after request = %+v", client.Stats())
	}
}

func TestClientContextCancellation(t *testing.T) {
	t.Run("pre-cancelled-context", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a"), nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := client.Get(ctx, "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeRequestAborted || proxyErr.HTTPStatus != 499 || proxyErr.Retryable {
			t.Fatalf("pre-cancelled error = %+v", proxyErr)
		}
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrRequestAborted) {
			t.Fatalf("errors.Is context.Canceled=%v ErrRequestAborted=%v", errors.Is(err, context.Canceled), errors.Is(err, ErrRequestAborted))
		}
		if transport.RequestCount() != 0 {
			t.Fatal("pre-cancelled context must not call the transport")
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Failures != 1 || stats.Attempts != 0 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("cancelled-during-transport", func(t *testing.T) {
		transport := &scriptedTransport{}
		ctx, cancel := context.WithCancel(context.Background())
		transport.handler = func(_ context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			cancel()
			return nil, context.Canceled
		}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		_, err := client.Get(ctx, "https://example.com/")
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrRequestAborted) {
			t.Fatalf("cancel during transport err = %v", err)
		}
		if transport.RequestCount() != 1 {
			t.Fatalf("transport calls = %d, want 1 (no retry)", transport.RequestCount())
		}
		stats := client.Stats()
		if stats.Requests != 1 || stats.Failures != 1 || stats.Attempts != 1 || stats.Retries != 0 || stats.GatewayErrors != 0 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("caller-deadline-during-transport", func(t *testing.T) {
		transport := &scriptedTransport{}
		transport.handler = func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		client := newTestClient(t, transport, testNodes("a", "b"), nil)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := client.Get(ctx, "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeRequestAborted {
			t.Fatalf("caller deadline error = %+v", proxyErr)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("errors.Is DeadlineExceeded = %v", errors.Is(err, context.DeadlineExceeded))
		}
		if transport.RequestCount() != 1 {
			t.Fatalf("transport calls = %d, want 1", transport.RequestCount())
		}
	})

	t.Run("cancelled-during-retry-sleep", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetTimeout, "slow", "req_sleep"), nil
		}}
		ctx, cancel := context.WithCancel(context.Background())
		sleepCalls := 0
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 200, "backoffMaxMs": 3000, "maxAttempts": 3},
		}, func(o *Options) {
			o.Sleeper = func(time.Duration) {
				sleepCalls++
				cancel()
			}
		})
		_, err := client.Get(ctx, "https://example.com/")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel during sleep err = %v", err)
		}
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeRequestAborted {
			t.Fatalf("cancel during sleep error = %+v", proxyErr)
		}
		if sleepCalls != 1 || transport.RequestCount() != 1 {
			t.Fatalf("sleeps=%d transport=%d, want 1 and 1", sleepCalls, transport.RequestCount())
		}
		stats := client.Stats()
		if stats.Retries != 0 || stats.Attempts != 1 || stats.GatewayErrors != 1 || stats.Failures != 1 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("nil-context-is-treated-as-background", func(t *testing.T) {
		transport := &scriptedTransport{}
		client := newTestClient(t, transport, testNodes("a"), nil)
		//nolint:staticcheck // deliberately passing a nil context to verify safety
		if _, err := client.Get(nil, "https://example.com/"); err != nil {
			t.Fatalf("nil context: %v", err)
		}
	})
}
