package spiderproxy

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Protocol error codes mirrored from packages/protocol/test-vectors/errors.json.
const (
	CodeAuthFailed            = "AUTH_FAILED"
	CodeAuthTimestampExpired  = "AUTH_TIMESTAMP_EXPIRED"
	CodeInvalidRequest        = "INVALID_REQUEST"
	CodeInvalidURL            = "INVALID_URL"
	CodeSSRFBlocked           = "SSRF_BLOCKED"
	CodeUnsupportedMethod     = "UNSUPPORTED_METHOD"
	CodeRequestTooLarge       = "REQUEST_TOO_LARGE"
	CodeResponseTooLarge      = "RESPONSE_TOO_LARGE"
	CodeTargetDNSFailed       = "TARGET_DNS_FAILED"
	CodeTargetConnectFailed   = "TARGET_CONNECT_FAILED"
	CodeTargetTLSFailed       = "TARGET_TLS_FAILED"
	CodeTargetTimeout         = "TARGET_TIMEOUT"
	CodeTargetRedirectBlocked = "TARGET_REDIRECT_BLOCKED"
	CodeTargetResponseError   = "TARGET_RESPONSE_ERROR"
	CodeRateLimited           = "RATE_LIMITED"
	CodeGatewayInternalError  = "GATEWAY_INTERNAL_ERROR"
	CodeLegacyDisabled        = "LEGACY_DISABLED"
	CodeNoHealthyNodes        = "NO_HEALTHY_NODES"
	CodeRequestAborted        = "REQUEST_ABORTED"
	CodeClientClosed          = "CLIENT_CLOSED"
)

// Canonical exception names. Each corresponds to an SDK error class in the
// cross-language protocol contract and to a sentinel error in this package.
const (
	ExceptionSpiderProxy     = "SpiderProxyError"
	ExceptionAuthentication  = "AuthenticationError"
	ExceptionInvalidRequest  = "InvalidRequestError"
	ExceptionSecurity        = "SecurityError"
	ExceptionPayloadTooLarge = "PayloadTooLargeError"
	ExceptionUpstream        = "UpstreamError"
	ExceptionRateLimited     = "RateLimitedError"
	ExceptionGateway         = "GatewayError"
	ExceptionNoHealthyNodes  = "NoHealthyNodesError"
)

// ErrorCodeInfo is the canonical metadata for a protocol error code.
type ErrorCodeInfo struct {
	Code          string `json:"code"`
	HTTPStatus    int    `json:"httpStatus"`
	Retryable     bool   `json:"retryable"`
	CanRetry      bool   `json:"canRetry"`
	CanSwitchNode bool   `json:"canSwitchNode"`
	Exception     string `json:"exception"`
}

// errorTable mirrors packages/protocol/test-vectors/errors.json. The vector
// file is authoritative and the test-suite verifies this table against it.
var errorTable = map[string]ErrorCodeInfo{
	CodeAuthFailed:            {Code: CodeAuthFailed, HTTPStatus: 401, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionAuthentication},
	CodeAuthTimestampExpired:  {Code: CodeAuthTimestampExpired, HTTPStatus: 401, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionAuthentication},
	CodeInvalidRequest:        {Code: CodeInvalidRequest, HTTPStatus: 400, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionInvalidRequest},
	CodeInvalidURL:            {Code: CodeInvalidURL, HTTPStatus: 400, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionInvalidRequest},
	CodeSSRFBlocked:           {Code: CodeSSRFBlocked, HTTPStatus: 403, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionSecurity},
	CodeUnsupportedMethod:     {Code: CodeUnsupportedMethod, HTTPStatus: 405, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionInvalidRequest},
	CodeRequestTooLarge:       {Code: CodeRequestTooLarge, HTTPStatus: 413, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionPayloadTooLarge},
	CodeResponseTooLarge:      {Code: CodeResponseTooLarge, HTTPStatus: 502, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionPayloadTooLarge},
	CodeTargetDNSFailed:       {Code: CodeTargetDNSFailed, HTTPStatus: 502, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionUpstream},
	CodeTargetConnectFailed:   {Code: CodeTargetConnectFailed, HTTPStatus: 502, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionUpstream},
	CodeTargetTLSFailed:       {Code: CodeTargetTLSFailed, HTTPStatus: 502, Retryable: false, CanRetry: false, CanSwitchNode: true, Exception: ExceptionUpstream},
	CodeTargetTimeout:         {Code: CodeTargetTimeout, HTTPStatus: 504, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionUpstream},
	CodeTargetRedirectBlocked: {Code: CodeTargetRedirectBlocked, HTTPStatus: 502, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionSecurity},
	CodeTargetResponseError:   {Code: CodeTargetResponseError, HTTPStatus: 502, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionUpstream},
	CodeRateLimited:           {Code: CodeRateLimited, HTTPStatus: 429, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionRateLimited},
	CodeGatewayInternalError:  {Code: CodeGatewayInternalError, HTTPStatus: 500, Retryable: true, CanRetry: true, CanSwitchNode: true, Exception: ExceptionGateway},
	CodeLegacyDisabled:        {Code: CodeLegacyDisabled, HTTPStatus: 410, Retryable: false, CanRetry: false, CanSwitchNode: false, Exception: ExceptionInvalidRequest},
}

// ErrorTable returns a copy of the canonical error metadata table keyed by code.
func ErrorTable() map[string]ErrorCodeInfo {
	out := make(map[string]ErrorCodeInfo, len(errorTable))
	for code, info := range errorTable {
		out[code] = info
	}
	return out
}

// ErrorInfo returns the canonical metadata for a protocol error code.
func ErrorInfo(code string) (ErrorCodeInfo, bool) {
	info, ok := errorTable[code]
	return info, ok
}

// IsKnownErrorCode reports whether code is part of the canonical error table.
func IsKnownErrorCode(code string) bool {
	_, ok := errorTable[code]
	return ok
}

// Classify returns the canonical exception name for a code. Unknown codes map
// to GatewayError, matching the other SDKs.
func Classify(code string) string {
	if info, ok := errorTable[code]; ok {
		return info.Exception
	}
	return ExceptionGateway
}

// nonHealthErrorCodes lists gateway errors that never affect node health.
var nonHealthErrorCodes = map[string]struct{}{
	CodeAuthFailed:            {},
	CodeAuthTimestampExpired:  {},
	CodeInvalidRequest:        {},
	CodeInvalidURL:            {},
	CodeSSRFBlocked:           {},
	CodeUnsupportedMethod:     {},
	CodeRequestTooLarge:       {},
	CodeResponseTooLarge:      {},
	CodeTargetRedirectBlocked: {},
	CodeLegacyDisabled:        {},
}

// IsNonHealthErrorCode reports whether a gateway error code leaves node health
// unchanged (deterministic validation failures).
func IsNonHealthErrorCode(code string) bool {
	_, ok := nonHealthErrorCodes[code]
	return ok
}

// Sentinel errors used with errors.Is to test the protocol exception class of
// a returned error.
var (
	ErrAuthentication  = errors.New("spiderproxy: authentication error")
	ErrInvalidRequest  = errors.New("spiderproxy: invalid request")
	ErrSecurity        = errors.New("spiderproxy: security error")
	ErrPayloadTooLarge = errors.New("spiderproxy: payload too large")
	ErrUpstream        = errors.New("spiderproxy: upstream error")
	ErrRateLimited     = errors.New("spiderproxy: rate limited")
	ErrGateway         = errors.New("spiderproxy: gateway error")
	ErrNoHealthyNodes  = errors.New("spiderproxy: no healthy nodes")
	ErrConfigError     = errors.New("spiderproxy: config error")
	ErrRequestAborted  = errors.New("spiderproxy: request aborted")
	ErrClientClosed    = errors.New("spiderproxy: client closed")
)

// ProxyError is the typed error returned for protocol, gateway, transport and
// local client errors. Exception holds the canonical exception class name from
// errors.json so errors.Is(err, ErrAuthentication) and friends work.
type ProxyError struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	Exception     string `json:"exception"`
	RequestID     string `json:"requestId,omitempty"`
	Retryable     bool   `json:"retryable"`
	CanRetry      bool   `json:"canRetry"`
	CanSwitchNode bool   `json:"canSwitchNode"`
	HTTPStatus    int    `json:"httpStatus"`
	NodeID        string `json:"nodeId,omitempty"`
	Cause         error  `json:"-"`
}

// Error implements the error interface.
func (e *ProxyError) Error() string {
	message := e.Message
	if message == "" {
		message = e.Code
	}
	if message == e.Code {
		return e.Code
	}
	return e.Code + ": " + message
}

// Unwrap returns the wrapped cause, if any.
func (e *ProxyError) Unwrap() error { return e.Cause }

// Kind returns the canonical exception class name.
func (e *ProxyError) Kind() string { return e.Exception }

// Is supports errors.Is against the package sentinel errors.
func (e *ProxyError) Is(target error) bool {
	switch target {
	case ErrAuthentication:
		return e.Exception == ExceptionAuthentication
	case ErrInvalidRequest:
		return e.Exception == ExceptionInvalidRequest
	case ErrSecurity:
		return e.Exception == ExceptionSecurity
	case ErrPayloadTooLarge:
		return e.Exception == ExceptionPayloadTooLarge
	case ErrUpstream:
		return e.Exception == ExceptionUpstream
	case ErrRateLimited:
		return e.Exception == ExceptionRateLimited
	case ErrGateway:
		return e.Exception == ExceptionGateway
	case ErrNoHealthyNodes:
		return e.Code == CodeNoHealthyNodes
	case ErrRequestAborted:
		return e.Code == CodeRequestAborted
	case ErrClientClosed:
		return e.Code == CodeClientClosed
	}
	return false
}

// ErrorOptions customises a ProxyError built with NewProxyError.
type ErrorOptions struct {
	RequestID  string
	Retryable  *bool
	HTTPStatus int
	NodeID     string
	Cause      error
}

func defaultMessage(message, code string) string {
	if message != "" {
		return message
	}
	return code
}

// CreateErrorFromCode builds the typed error for a canonical error code.
// Unknown codes map to GatewayError with HTTP status 500 and are not retryable.
func CreateErrorFromCode(code, message string) *ProxyError {
	message = defaultMessage(message, code)
	info, ok := errorTable[code]
	if !ok {
		return &ProxyError{
			Code:       code,
			Message:    message,
			Exception:  ExceptionGateway,
			HTTPStatus: 500,
		}
	}
	return &ProxyError{
		Code:          code,
		Message:       message,
		Exception:     info.Exception,
		Retryable:     info.Retryable,
		CanRetry:      info.CanRetry,
		CanSwitchNode: info.CanSwitchNode,
		HTTPStatus:    info.HTTPStatus,
	}
}

// NewProxyError builds a ProxyError for code and applies overrides from opts.
func NewProxyError(code, message string, opts ErrorOptions) *ProxyError {
	err := CreateErrorFromCode(code, message)
	if opts.RequestID != "" {
		err.RequestID = opts.RequestID
	}
	if opts.Retryable != nil {
		err.Retryable = *opts.Retryable
	}
	if opts.HTTPStatus > 0 {
		err.HTTPStatus = opts.HTTPStatus
	}
	if opts.NodeID != "" {
		err.NodeID = opts.NodeID
	}
	err.Cause = opts.Cause
	return err
}

// ErrorEnvelopeInput describes a gateway error response to map.
type ErrorEnvelopeInput struct {
	Code            string
	StatusCode      int
	Body            []byte
	RequestIDHeader string
	NodeID          string
}

type errorEnvelopeBody struct {
	Error *struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"requestId"`
		Retryable *bool  `json:"retryable"`
	} `json:"error"`
}

// ErrorFromEnvelope maps a gateway error response (X-SP-Error-Code header plus
// optional JSON envelope) to a typed ProxyError.
func ErrorFromEnvelope(in ErrorEnvelopeInput) *ProxyError {
	var parsed errorEnvelopeBody
	if len(in.Body) > 0 {
		_ = json.Unmarshal(in.Body, &parsed)
	}
	envelope := parsed.Error

	code := in.Code
	if code == "" {
		if envelope != nil && envelope.Code != "" {
			code = envelope.Code
		} else {
			code = CodeGatewayInternalError
		}
	}
	message := code
	if envelope != nil && envelope.Message != "" {
		message = envelope.Message
	}
	requestID := ""
	if envelope != nil && envelope.RequestID != "" {
		requestID = envelope.RequestID
	} else if in.RequestIDHeader != "" {
		requestID = in.RequestIDHeader
	}
	info, known := errorTable[code]
	retryable := false
	if known {
		retryable = info.Retryable
	} else if envelope != nil && envelope.Retryable != nil {
		retryable = *envelope.Retryable
	}
	status := 500
	if known {
		status = info.HTTPStatus
	}
	if in.StatusCode > 0 {
		status = in.StatusCode
	}
	var result *ProxyError
	if known {
		result = CreateErrorFromCode(code, message)
		result.Retryable = retryable
		result.HTTPStatus = status
	} else {
		result = &ProxyError{
			Code:       code,
			Message:    message,
			Exception:  ExceptionGateway,
			Retryable:  retryable,
			HTTPStatus: status,
		}
	}
	result.RequestID = requestID
	result.NodeID = in.NodeID
	return result
}

// ConfigError reports invalid configuration or configuration loading failures.
type ConfigError struct {
	Message string
	Cause   error
}

// Error implements the error interface.
func (e *ConfigError) Error() string {
	if e.Cause != nil {
		return e.Message + ": " + e.Cause.Error()
	}
	return e.Message
}

// Unwrap returns the wrapped cause, if any.
func (e *ConfigError) Unwrap() error { return e.Cause }

// Is supports errors.Is(err, ErrConfigError).
func (e *ConfigError) Is(target error) bool { return target == ErrConfigError }

func configErrorf(format string, args ...any) *ConfigError {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

func noHealthyNodesError() *ProxyError {
	return &ProxyError{
		Code:       CodeNoHealthyNodes,
		Message:    "No healthy proxy nodes available",
		Exception:  ExceptionNoHealthyNodes,
		HTTPStatus: 503,
	}
}

func abortedError(cause error) *ProxyError {
	if cause == nil {
		cause = fmt.Errorf("request aborted")
	}
	return &ProxyError{
		Code:       CodeRequestAborted,
		Message:    "Request aborted: " + cause.Error(),
		Exception:  ExceptionSpiderProxy,
		HTTPStatus: 499,
		Cause:      cause,
	}
}

func clientClosedError() *ProxyError {
	return &ProxyError{
		Code:       CodeClientClosed,
		Message:    "SpiderProxy client is closed",
		Exception:  ExceptionSpiderProxy,
		HTTPStatus: 0,
	}
}

func newCodeError(nodeID, code, message string, cause error) *ProxyError {
	err := CreateErrorFromCode(code, message)
	err.NodeID = nodeID
	err.Cause = cause
	return err
}
