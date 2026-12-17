package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract retry (go) FAILED: "+format+"\n", args...)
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

type retryFile struct {
	Version int            `json:"version"`
	Config  sp.RetryConfig `json:"config"`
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

func main() {
	data, err := os.ReadFile(filepath.Join(repoRoot(), "packages", "protocol", "test-vectors", "retry.json"))
	check(err == nil, "read retry.json: %v", err)
	var file retryFile
	check(json.Unmarshal(data, &file) == nil, "parse retry.json")
	check(file.Version == 1 && len(file.Cases) > 0 && len(file.BackoffCases) > 0, "unexpected retry vector file")

	checks := 0
	for _, entry := range file.Cases {
		outcome := sp.RetryOutcome{Kind: sp.RetryOutcomeKind(entry.Outcome.Kind)}
		switch outcome.Kind {
		case sp.OutcomeGatewayError:
			outcome.Code = entry.Outcome.Code
		case sp.OutcomeTargetStatus:
			outcome.Status = entry.Outcome.Status
		}
		got := sp.ShouldRetry(entry.Method, outcome, entry.Attempt, entry.MaxAttempts, entry.Idempotent, entry.DeadlineExceeded, file.Config)
		check(got == entry.Expected, "%s: ShouldRetry = %v, want %v", entry.ID, got, entry.Expected)
		checks++
	}
	for _, entry := range file.BackoffCases {
		cfg := sp.RetryConfig{BackoffBaseMs: entry.BackoffBaseMs, BackoffMaxMs: entry.BackoffMaxMs, Jitter: entry.Jitter}
		rngValue := entry.RNG
		got := sp.ComputeBackoff(entry.Attempt, cfg, func() float64 { return rngValue })
		check(got == entry.ExpectedMs, "%s: ComputeBackoff = %d, want %d", entry.ID, got, entry.ExpectedMs)
		checks++
	}
	fmt.Printf("ok retry (go): %d checks passed (%d decision cases, %d backoff cases)\n", checks, len(file.Cases), len(file.BackoffCases))
}
