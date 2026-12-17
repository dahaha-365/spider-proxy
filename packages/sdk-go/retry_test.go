package spiderproxy

import (
	"math"
	"testing"
)

type retryVectorFile struct {
	Version int         `json:"version"`
	Config  RetryConfig `json:"config"`
	Cases   []struct {
		ID      string `json:"id"`
		Method  string `json:"method"`
		Outcome struct {
			Kind   string `json:"kind"`
			Code   string `json:"code"`
			Status int    `json:"status"`
		} `json:"outcome"`
		Attempt          int  `json:"attempt"`
		MaxAttempts      int  `json:"maxAttempts"`
		Idempotent       bool `json:"idempotent"`
		DeadlineExceeded bool `json:"deadlineExceeded"`
		Expected         bool `json:"expected"`
	} `json:"cases"`
	BackoffCases []struct {
		ID            string  `json:"id"`
		Attempt       int     `json:"attempt"`
		BackoffBaseMs int     `json:"backoffBaseMs"`
		BackoffMaxMs  int     `json:"backoffMaxMs"`
		Jitter        bool    `json:"jitter"`
		RNG           float64 `json:"rng"`
		ExpectedMs    int     `json:"expectedMs"`
	} `json:"backoffCases"`
}

func loadRetryVectors(t *testing.T) retryVectorFile {
	t.Helper()
	var file retryVectorFile
	readJSONFile(t, repoPath(t, "packages", "protocol", "test-vectors", "retry.json"), &file)
	if file.Version != 1 || len(file.Cases) == 0 || len(file.BackoffCases) == 0 {
		t.Fatalf("unexpected retry vector file: %+v", file)
	}
	return file
}

func TestRetrySharedDecisionCases(t *testing.T) {
	file := loadRetryVectors(t)
	for _, entry := range file.Cases {
		t.Run(entry.ID, func(t *testing.T) {
			outcome := RetryOutcome{Kind: RetryOutcomeKind(entry.Outcome.Kind)}
			switch outcome.Kind {
			case OutcomeGatewayError:
				outcome.Code = entry.Outcome.Code
			case OutcomeTargetStatus:
				outcome.Status = entry.Outcome.Status
			}
			got := ShouldRetry(entry.Method, outcome, entry.Attempt, entry.MaxAttempts, entry.Idempotent, entry.DeadlineExceeded, file.Config)
			if got != entry.Expected {
				t.Fatalf("%s: ShouldRetry = %v, want %v", entry.ID, got, entry.Expected)
			}
		})
	}
}

func TestRetrySharedBackoffCases(t *testing.T) {
	file := loadRetryVectors(t)
	for _, entry := range file.BackoffCases {
		t.Run(entry.ID, func(t *testing.T) {
			cfg := RetryConfig{
				BackoffBaseMs: entry.BackoffBaseMs,
				BackoffMaxMs:  entry.BackoffMaxMs,
				Jitter:        entry.Jitter,
			}
			rngValue := entry.RNG
			got := ComputeBackoff(entry.Attempt, cfg, func() float64 { return rngValue })
			if got != entry.ExpectedMs {
				t.Fatalf("%s: ComputeBackoff = %d, want %d", entry.ID, got, entry.ExpectedMs)
			}
		})
	}
}

func TestShouldRetryEdgeCases(t *testing.T) {
	cfg := DefaultRetryConfig()
	gatewayConnect := RetryOutcome{Kind: OutcomeGatewayError, Code: CodeTargetConnectFailed}

	if !ShouldRetry("get", gatewayConnect, 1, 3, false, false, cfg) {
		t.Fatal("lowercase get must be normalised")
	}
	if ShouldRetry("GET", gatewayConnect, 1, 1, false, false, cfg) {
		t.Fatal("attempt >= maxAttempts must not retry")
	}
	if ShouldRetry("GET", gatewayConnect, 4, 3, false, false, cfg) {
		t.Fatal("attempt beyond maxAttempts must not retry")
	}
	if ShouldRetry("GET", gatewayConnect, 1, 3, false, true, cfg) {
		t.Fatal("deadlineExceeded must not retry")
	}
	if ShouldRetry("GET", RetryOutcome{Kind: OutcomeGatewayError, Code: "UNKNOWN_CODE"}, 1, 3, false, false, cfg) {
		t.Fatal("unknown gateway code must not retry")
	}
	if ShouldRetry("GET", RetryOutcome{Kind: OutcomeGatewayError, Code: CodeTargetTLSFailed}, 1, 3, false, false, cfg) {
		t.Fatal("TARGET_TLS_FAILED has retryable=false and must not retry")
	}
	if ShouldRetry("GET", RetryOutcome{Kind: OutcomeSuccess, Status: 200}, 1, 3, false, false, cfg) {
		t.Fatal("success must not retry")
	}
	if ShouldRetry("GET", RetryOutcome{Kind: RetryOutcomeKind("other")}, 1, 3, false, false, cfg) {
		t.Fatal("unknown outcome kind must not retry")
	}
	// retryableMethods match is case-insensitive in config too.
	lowerCfg := cfg
	lowerCfg.RetryableMethods = []string{"get"}
	if !ShouldRetry("GET", gatewayConnect, 1, 3, false, false, lowerCfg) {
		t.Fatal("config retryableMethods must be compared case-insensitively")
	}
	// Idempotent overrides the method check.
	if !ShouldRetry("POST", RetryOutcome{Kind: OutcomeTargetStatus, Status: 503}, 1, 3, true, false, cfg) {
		t.Fatal("idempotent POST must be replay-safe")
	}
	if ShouldRetry("POST", RetryOutcome{Kind: OutcomeTargetStatus, Status: 503}, 1, 3, false, false, cfg) {
		t.Fatal("non-idempotent POST must not retry")
	}
	// RATE_LIMITED at attempt 2 with maxAttempts 3 is allowed.
	if !ShouldRetry("GET", RetryOutcome{Kind: OutcomeGatewayError, Code: CodeRateLimited}, 2, 3, false, false, cfg) {
		t.Fatal("retryable RATE_LIMITED at attempt 2 must retry")
	}
	// Custom retryableStatuses.
	custom := cfg
	custom.RetryableStatuses = []int{418}
	if !ShouldRetry("HEAD", RetryOutcome{Kind: OutcomeTargetStatus, Status: 418}, 1, 2, false, false, custom) {
		t.Fatal("custom retryable status must retry")
	}
	if ShouldRetry("HEAD", RetryOutcome{Kind: OutcomeTargetStatus, Status: 503}, 1, 2, false, false, custom) {
		t.Fatal("removed retryable status must not retry")
	}
}

func TestComputeBackoffEdgeCases(t *testing.T) {
	cfg := RetryConfig{BackoffBaseMs: 200, BackoffMaxMs: 3000, Jitter: false}
	if got := ComputeBackoff(0, cfg, nil); got != 200 {
		t.Fatalf("attempt 0 backoff = %d, want 200", got)
	}
	if got := ComputeBackoff(-3, cfg, nil); got != 200 {
		t.Fatalf("negative attempt backoff = %d, want 200", got)
	}
	if got := ComputeBackoff(1, cfg, nil); got != 200 {
		t.Fatalf("attempt 1 backoff = %d", got)
	}
	if got := ComputeBackoff(2, cfg, nil); got != 400 {
		t.Fatalf("attempt 2 backoff = %d", got)
	}
	if got := ComputeBackoff(3, cfg, nil); got != 800 {
		t.Fatalf("attempt 3 backoff = %d", got)
	}
	if got := ComputeBackoff(10, cfg, nil); got != 3000 {
		t.Fatalf("attempt 10 backoff = %d, want cap 3000", got)
	}
	if got := ComputeBackoff(2000, cfg, nil); got != 3000 {
		t.Fatalf("huge attempt backoff = %d, want cap 3000", got)
	}

	jitterCfg := RetryConfig{BackoffBaseMs: 100, BackoffMaxMs: 1000, Jitter: true}
	// nil RNG behaves like 0 -> floor(0) = 0.
	if got := ComputeBackoff(1, jitterCfg, nil); got != 0 {
		t.Fatalf("nil rng jitter = %d, want 0", got)
	}
	// NaN / Inf / out of range RNG values are clamped.
	if got := ComputeBackoff(1, jitterCfg, func() float64 { return math.NaN() }); got != 0 {
		t.Fatalf("NaN rng jitter = %d, want 0", got)
	}
	if got := ComputeBackoff(1, jitterCfg, func() float64 { return math.Inf(1) }); got != 0 {
		t.Fatalf("Inf rng jitter = %d, want 0", got)
	}
	if got := ComputeBackoff(1, jitterCfg, func() float64 { return -5 }); got != 0 {
		t.Fatalf("negative rng jitter = %d, want 0", got)
	}
	if got := ComputeBackoff(1, jitterCfg, func() float64 { return 1 }); got != 99 {
		t.Fatalf("rng=1 jitter = %d, want 99 (clamped below base)", got)
	}
	if got := ComputeBackoff(1, jitterCfg, func() float64 { return 0.999 }); got != 99 {
		t.Fatalf("rng=0.999 jitter = %d, want 99", got)
	}
	if got := ComputeBackoff(2, jitterCfg, func() float64 { return 0.5 }); got != 100 {
		t.Fatalf("attempt 2 jitter = %d, want 100", got)
	}
	// Default retry config matches the documented defaults.
	defaults := DefaultRetryConfig()
	if defaults.MaxAttempts != 3 || defaults.BackoffBaseMs != 200 || defaults.BackoffMaxMs != 3000 || !defaults.Jitter {
		t.Fatalf("unexpected retry defaults: %+v", defaults)
	}
	if len(defaults.RetryableMethods) != 3 || len(defaults.RetryableStatuses) != 7 {
		t.Fatalf("unexpected retry default lists: %+v", defaults)
	}
}
