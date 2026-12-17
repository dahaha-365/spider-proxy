package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract errors (go) FAILED: "+format+"\n", args...)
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

func sentinelFor(exception string) error {
	switch exception {
	case "AuthenticationError":
		return sp.ErrAuthentication
	case "InvalidRequestError":
		return sp.ErrInvalidRequest
	case "SecurityError":
		return sp.ErrSecurity
	case "PayloadTooLargeError":
		return sp.ErrPayloadTooLarge
	case "UpstreamError":
		return sp.ErrUpstream
	case "RateLimitedError":
		return sp.ErrRateLimited
	case "GatewayError":
		return sp.ErrGateway
	default:
		return nil
	}
}

type errorVector struct {
	Code          string `json:"code"`
	HTTPStatus    int    `json:"httpStatus"`
	Retryable     bool   `json:"retryable"`
	CanRetry      bool   `json:"canRetry"`
	CanSwitchNode bool   `json:"canSwitchNode"`
	Exception     string `json:"exception"`
}

func main() {
	data, err := os.ReadFile(filepath.Join(repoRoot(), "packages", "protocol", "test-vectors", "errors.json"))
	check(err == nil, "read errors.json: %v", err)
	var file struct {
		Version int           `json:"version"`
		Errors  []errorVector `json:"errors"`
	}
	check(json.Unmarshal(data, &file) == nil, "parse errors.json")
	check(file.Version == 1 && len(file.Errors) > 0, "unexpected errors vector file")
	check(len(sp.ErrorTable()) == len(file.Errors), "ErrorTable has %d entries, vector has %d", len(sp.ErrorTable()), len(file.Errors))

	checks := 0
	for _, entry := range file.Errors {
		info, ok := sp.ErrorInfo(entry.Code)
		check(ok, "%s missing from ErrorInfo", entry.Code)
		want := sp.ErrorCodeInfo{
			Code:          entry.Code,
			HTTPStatus:    entry.HTTPStatus,
			Retryable:     entry.Retryable,
			CanRetry:      entry.CanRetry,
			CanSwitchNode: entry.CanSwitchNode,
			Exception:     entry.Exception,
		}
		check(info == want, "%s metadata = %+v, want %+v", entry.Code, info, want)
		check(sp.IsKnownErrorCode(entry.Code), "%s IsKnownErrorCode", entry.Code)
		check(sp.Classify(entry.Code) == entry.Exception, "%s Classify", entry.Code)

		err := sp.CreateErrorFromCode(entry.Code, "contract")
		check(err.Code == entry.Code, "%s code = %s", entry.Code, err.Code)
		check(err.Exception == entry.Exception, "%s exception = %s, want %s", entry.Code, err.Exception, entry.Exception)
		check(err.HTTPStatus == entry.HTTPStatus, "%s httpStatus = %d, want %d", entry.Code, err.HTTPStatus, entry.HTTPStatus)
		check(err.Retryable == entry.Retryable, "%s retryable", entry.Code)
		check(err.CanRetry == entry.CanRetry, "%s canRetry", entry.Code)
		check(err.CanSwitchNode == entry.CanSwitchNode, "%s canSwitchNode", entry.Code)
		check(err.Message == "contract", "%s message", entry.Code)

		var proxyErr *sp.ProxyError
		check(errors.As(err, &proxyErr), "%s errors.As(*ProxyError)", entry.Code)
		sentinel := sentinelFor(entry.Exception)
		check(sentinel != nil, "%s no sentinel for %s", entry.Code, entry.Exception)
		check(errors.Is(err, sentinel), "%s errors.Is(%s)", entry.Code, entry.Exception)
		checks += 10
	}
	fmt.Printf("ok errors (go): %d checks passed across %d error codes\n", checks, len(file.Errors))
}
