package spiderproxy

import (
	"math"
	"strings"
)

// RetryOutcomeKind identifies the kind of attempt outcome a retry decision is
// based on.
type RetryOutcomeKind string

const (
	// OutcomeGatewayError is a gateway error identified by a protocol code.
	OutcomeGatewayError RetryOutcomeKind = "gateway_error"
	// OutcomeTargetStatus is a target response status without X-SP-Error-Code.
	OutcomeTargetStatus RetryOutcomeKind = "target_status"
	// OutcomeSuccess is a successful attempt.
	OutcomeSuccess RetryOutcomeKind = "success"
)

// RetryOutcome describes the outcome of one attempt.
type RetryOutcome struct {
	Kind   RetryOutcomeKind
	Code   string
	Status int
}

// ShouldRetry implements the unified retry decision table from
// packages/protocol/scheduler/retry.md.
func ShouldRetry(method string, outcome RetryOutcome, attempt, maxAttempts int, idempotent, deadlineExceeded bool, cfg RetryConfig) bool {
	upper := upperASCII(method)
	secureReplay := idempotent
	if !secureReplay {
		for _, candidate := range cfg.RetryableMethods {
			if upperASCII(candidate) == upper {
				secureReplay = true
				break
			}
		}
	}
	if attempt >= maxAttempts {
		return false
	}
	if deadlineExceeded {
		return false
	}
	switch outcome.Kind {
	case OutcomeSuccess:
		return false
	case OutcomeGatewayError:
		if !secureReplay {
			return false
		}
		info, ok := errorTable[outcome.Code]
		return ok && info.Retryable && info.CanRetry
	case OutcomeTargetStatus:
		if !secureReplay {
			return false
		}
		for _, status := range cfg.RetryableStatuses {
			if status == outcome.Status {
				return true
			}
		}
		return false
	}
	return false
}

// ComputeBackoff returns the backoff delay in milliseconds before the next
// attempt for the failed 1-based attempt number:
//
//	base  = min(backoffMaxMs, backoffBaseMs * 2^(attempt-1))
//	delay = jitter ? floor(rng() * base) : base
func ComputeBackoff(attempt int, cfg RetryConfig, rng func() float64) int {
	exponent := attempt - 1
	if exponent < 0 {
		exponent = 0
	}
	baseF := float64(cfg.BackoffBaseMs) * math.Pow(2, float64(exponent))
	base := cfg.BackoffMaxMs
	if baseF < float64(cfg.BackoffMaxMs) {
		base = int(baseF)
	}
	if base < 0 {
		base = 0
	}
	if !cfg.Jitter {
		return base
	}
	raw := 0.0
	if rng != nil {
		raw = rng()
	}
	r := 0.0
	if !math.IsNaN(raw) && !math.IsInf(raw, 0) {
		r = raw
		if r < 0 {
			r = 0
		}
		if r > 0.9999999999999999 {
			r = 0.9999999999999999
		}
	}
	return int(math.Floor(r * float64(base)))
}

func upperASCII(value string) string {
	return strings.ToUpper(value)
}
