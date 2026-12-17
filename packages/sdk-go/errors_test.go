package spiderproxy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type errorVector struct {
	Code          string `json:"code"`
	HTTPStatus    int    `json:"httpStatus"`
	Retryable     bool   `json:"retryable"`
	CanRetry      bool   `json:"canRetry"`
	CanSwitchNode bool   `json:"canSwitchNode"`
	Exception     string `json:"exception"`
}

type errorVectorFile struct {
	Version int           `json:"version"`
	Errors  []errorVector `json:"errors"`
}

func sentinelForException(exception string) error {
	switch exception {
	case ExceptionAuthentication:
		return ErrAuthentication
	case ExceptionInvalidRequest:
		return ErrInvalidRequest
	case ExceptionSecurity:
		return ErrSecurity
	case ExceptionPayloadTooLarge:
		return ErrPayloadTooLarge
	case ExceptionUpstream:
		return ErrUpstream
	case ExceptionRateLimited:
		return ErrRateLimited
	case ExceptionGateway:
		return ErrGateway
	default:
		return nil
	}
}

func allErrorSentinels() []error {
	return []error{ErrAuthentication, ErrInvalidRequest, ErrSecurity, ErrPayloadTooLarge, ErrUpstream, ErrRateLimited, ErrGateway}
}

func TestErrorsSharedVectorTable(t *testing.T) {
	var file errorVectorFile
	readJSONFile(t, repoPath(t, "packages", "protocol", "test-vectors", "errors.json"), &file)
	if file.Version != 1 {
		t.Fatalf("unexpected version %d", file.Version)
	}
	if len(ErrorTable()) != len(file.Errors) {
		t.Fatalf("ErrorTable has %d entries, vector has %d", len(ErrorTable()), len(file.Errors))
	}
	for _, entry := range file.Errors {
		t.Run(entry.Code, func(t *testing.T) {
			info, ok := ErrorInfo(entry.Code)
			if !ok {
				t.Fatalf("ErrorInfo(%s) not found", entry.Code)
			}
			want := ErrorCodeInfo{
				Code:          entry.Code,
				HTTPStatus:    entry.HTTPStatus,
				Retryable:     entry.Retryable,
				CanRetry:      entry.CanRetry,
				CanSwitchNode: entry.CanSwitchNode,
				Exception:     entry.Exception,
			}
			if info != want {
				t.Fatalf("ErrorInfo(%s) = %+v, want %+v", entry.Code, info, want)
			}
			if !IsKnownErrorCode(entry.Code) {
				t.Fatalf("IsKnownErrorCode(%s) = false", entry.Code)
			}
			if got := Classify(entry.Code); got != entry.Exception {
				t.Fatalf("Classify(%s) = %s, want %s", entry.Code, got, entry.Exception)
			}
			err := CreateErrorFromCode(entry.Code, "contract")
			if err.Code != entry.Code || err.HTTPStatus != entry.HTTPStatus || err.Retryable != entry.Retryable {
				t.Fatalf("CreateErrorFromCode(%s) = %+v", entry.Code, err)
			}
			if err.Exception != entry.Exception || err.Kind() != entry.Exception {
				t.Fatalf("exception = %s kind = %s, want %s", err.Exception, err.Kind(), entry.Exception)
			}
			if err.CanRetry != entry.CanRetry || err.CanSwitchNode != entry.CanSwitchNode {
				t.Fatalf("retry metadata mismatch for %s: %+v", entry.Code, err)
			}
			if err.Message != "contract" {
				t.Fatalf("message = %q", err.Message)
			}
			var proxyErr *ProxyError
			if !errors.As(error(err), &proxyErr) {
				t.Fatalf("errors.As(*ProxyError) failed for %s", entry.Code)
			}
			target := sentinelForException(entry.Exception)
			if target == nil {
				t.Fatalf("no sentinel for exception %s", entry.Exception)
			}
			if !errors.Is(err, target) {
				t.Fatalf("errors.Is(%s, sentinel %s) = false", entry.Code, entry.Exception)
			}
			for _, other := range allErrorSentinels() {
				if other == target {
					continue
				}
				if errors.Is(err, other) {
					t.Fatalf("errors.Is(%s, wrong sentinel) = true", entry.Code)
				}
			}
			if !strings.Contains(err.Error(), entry.Code) {
				t.Fatalf("Error() = %q does not contain code", err.Error())
			}
		})
	}
}

func TestErrorDefaultMessageAndUnknownCode(t *testing.T) {
	err := CreateErrorFromCode(CodeAuthFailed, "")
	if err.Message != CodeAuthFailed || err.Error() != CodeAuthFailed {
		t.Fatalf("default message = %q, Error() = %q", err.Message, err.Error())
	}
	withMsg := CreateErrorFromCode(CodeAuthFailed, "bad signature")
	if withMsg.Error() != CodeAuthFailed+": bad signature" {
		t.Fatalf("Error() = %q", withMsg.Error())
	}

	if _, ok := ErrorInfo("NOT_A_REAL_CODE"); ok {
		t.Fatal("unknown code reported as known")
	}
	if IsKnownErrorCode("NOT_A_REAL_CODE") {
		t.Fatal("unknown code reported as known")
	}
	if Classify("NOT_A_REAL_CODE") != ExceptionGateway {
		t.Fatal("unknown code must classify as GatewayError")
	}
	unknown := CreateErrorFromCode("NOT_A_REAL_CODE", "boom")
	if unknown.Exception != ExceptionGateway || unknown.HTTPStatus != 500 || unknown.Retryable {
		t.Fatalf("unknown code error = %+v", unknown)
	}
	if !errors.Is(unknown, ErrGateway) {
		t.Fatal("unknown code must map to ErrGateway")
	}
}

func TestErrorTableReturnsCopy(t *testing.T) {
	table := ErrorTable()
	table[CodeAuthFailed] = ErrorCodeInfo{Code: "MUTATED"}
	if info, _ := ErrorInfo(CodeAuthFailed); info.Code != CodeAuthFailed {
		t.Fatal("mutating ErrorTable() result mutated the canonical table")
	}
}

func TestNewProxyErrorOverrides(t *testing.T) {
	retry := true
	err := NewProxyError(CodeAuthFailed, "custom", ErrorOptions{
		RequestID:  "req-1",
		Retryable:  &retry,
		HTTPStatus: 418,
		NodeID:     "node-a",
		Cause:      context.Canceled,
	})
	if err.RequestID != "req-1" || !err.Retryable || err.HTTPStatus != 418 || err.NodeID != "node-a" {
		t.Fatalf("overrides not applied: %+v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("Cause not unwrapped")
	}
	if !errors.Is(err, ErrAuthentication) {
		t.Fatal("sentinel mapping lost")
	}
}

func TestErrorFromEnvelope(t *testing.T) {
	body := []byte(`{"error":{"code":"RATE_LIMITED","message":"slow down","requestId":"req_429","retryable":true}}`)
	err := ErrorFromEnvelope(ErrorEnvelopeInput{
		Code:            "RATE_LIMITED",
		StatusCode:      429,
		Body:            body,
		RequestIDHeader: "req_header",
		NodeID:          "node-1",
	})
	if err.Code != "RATE_LIMITED" || err.Message != "slow down" || err.RequestID != "req_429" {
		t.Fatalf("envelope parse = %+v", err)
	}
	if err.HTTPStatus != 429 || !err.Retryable || err.NodeID != "node-1" || err.Exception != ExceptionRateLimited {
		t.Fatalf("envelope metadata = %+v", err)
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatal("envelope error does not map to ErrRateLimited")
	}

	// Header-only code with no/invalid body falls back to defaults.
	headerOnly := ErrorFromEnvelope(ErrorEnvelopeInput{Code: "SSRF_BLOCKED", StatusCode: 403, Body: []byte("not json"), RequestIDHeader: "req_h", NodeID: "n"})
	if headerOnly.Message != "SSRF_BLOCKED" || headerOnly.RequestID != "req_h" || !errors.Is(headerOnly, ErrSecurity) {
		t.Fatalf("header-only envelope = %+v", headerOnly)
	}
	if headerOnly.HTTPStatus != 403 {
		t.Fatalf("status = %d", headerOnly.HTTPStatus)
	}

	// Envelope code is used when the input code is empty; empty everything maps to GATEWAY_INTERNAL_ERROR.
	fromBody := ErrorFromEnvelope(ErrorEnvelopeInput{Body: []byte(`{"error":{"code":"TARGET_TIMEOUT","message":"too slow"}}`)})
	if fromBody.Code != "TARGET_TIMEOUT" || fromBody.HTTPStatus != 504 || !fromBody.Retryable || !errors.Is(fromBody, ErrUpstream) {
		t.Fatalf("body-only envelope = %+v", fromBody)
	}
	empty := ErrorFromEnvelope(ErrorEnvelopeInput{Body: []byte(`{}`)})
	if empty.Code != CodeGatewayInternalError || empty.HTTPStatus != 500 || !empty.Retryable || empty.Message != CodeGatewayInternalError {
		t.Fatalf("empty envelope = %+v", empty)
	}

	// Unknown code: exception is GatewayError, retryable comes from the envelope, status from the response.
	unknown := ErrorFromEnvelope(ErrorEnvelopeInput{
		Code:       "FUTURE_CODE",
		StatusCode: 503,
		Body:       []byte(`{"error":{"code":"FUTURE_CODE","message":"later","retryable":true}}`),
	})
	if unknown.Exception != ExceptionGateway || !unknown.Retryable || unknown.HTTPStatus != 503 || unknown.Message != "later" {
		t.Fatalf("unknown envelope = %+v", unknown)
	}
	if !errors.Is(unknown, ErrGateway) {
		t.Fatal("unknown envelope must map to ErrGateway")
	}
	unknownNotRetryable := ErrorFromEnvelope(ErrorEnvelopeInput{Code: "FUTURE_CODE", StatusCode: 500})
	if unknownNotRetryable.Retryable || unknownNotRetryable.Exception != ExceptionGateway {
		t.Fatalf("unknown envelope defaults = %+v", unknownNotRetryable)
	}

	// Header request id is the fallback when the envelope has none.
	fallbackID := ErrorFromEnvelope(ErrorEnvelopeInput{Code: "INVALID_REQUEST", StatusCode: 400, RequestIDHeader: "req_header"})
	if fallbackID.RequestID != "req_header" {
		t.Fatalf("request id fallback = %q", fallbackID.RequestID)
	}
}

func TestNonHealthErrorCodes(t *testing.T) {
	expected := map[string]bool{
		CodeAuthFailed:            true,
		CodeAuthTimestampExpired:  true,
		CodeInvalidRequest:        true,
		CodeInvalidURL:            true,
		CodeSSRFBlocked:           true,
		CodeUnsupportedMethod:     true,
		CodeRequestTooLarge:       true,
		CodeResponseTooLarge:      true,
		CodeTargetRedirectBlocked: true,
		CodeLegacyDisabled:        true,
	}
	for code := range ErrorTable() {
		want := expected[code]
		if got := IsNonHealthErrorCode(code); got != want {
			t.Fatalf("IsNonHealthErrorCode(%s) = %v, want %v", code, got, want)
		}
	}
	if len(expected) != 10 {
		t.Fatalf("expected 10 non-health codes, have %d", len(expected))
	}
}

func TestConfigErrorType(t *testing.T) {
	cause := errors.New("boom")
	err := &ConfigError{Message: "bad config", Cause: cause}
	if !errors.Is(err, ErrConfigError) {
		t.Fatal("ConfigError must match ErrConfigError")
	}
	if !errors.Is(err, cause) {
		t.Fatal("ConfigError must unwrap cause")
	}
	var configErr *ConfigError
	if !errors.As(err, &configErr) || configErr.Message != "bad config" {
		t.Fatalf("errors.As failed: %+v", configErr)
	}
	if err.Error() != "bad config: boom" {
		t.Fatalf("Error() = %q", err.Error())
	}
	if (&ConfigError{Message: "only"}).Error() != "only" {
		t.Fatal("Error() without cause mismatch")
	}
	generated := configErrorf("bad %s", "value")
	if !errors.Is(generated, ErrConfigError) || generated.Message != "bad value" {
		t.Fatalf("configErrorf = %+v", generated)
	}
}

func TestLocalSentinelErrors(t *testing.T) {
	closed := clientClosedError()
	if !errors.Is(closed, ErrClientClosed) || closed.Code != CodeClientClosed || closed.HTTPStatus != 0 {
		t.Fatalf("clientClosedError = %+v", closed)
	}
	aborted := abortedError(context.Canceled)
	if !errors.Is(aborted, ErrRequestAborted) || !errors.Is(aborted, context.Canceled) {
		t.Fatalf("abortedError = %+v", aborted)
	}
	if aborted.Code != CodeRequestAborted || aborted.HTTPStatus != 499 || aborted.Retryable {
		t.Fatalf("abortedError metadata = %+v", aborted)
	}
	if errors.Is(closed, ErrAuthentication) || errors.Is(closed, ErrGateway) {
		t.Fatal("closed error must not match unrelated sentinels")
	}
	noNodes := noHealthyNodesError()
	if !errors.Is(noNodes, ErrNoHealthyNodes) || noNodes.Code != CodeNoHealthyNodes || noNodes.HTTPStatus != 503 || noNodes.Retryable {
		t.Fatalf("noHealthyNodesError = %+v", noNodes)
	}
	var proxyErr *ProxyError
	if !errors.As(noNodes, &proxyErr) || proxyErr.Exception != ExceptionNoHealthyNodes {
		t.Fatalf("noHealthyNodesError exception = %+v", noNodes)
	}
}
