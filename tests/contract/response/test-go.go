package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract response (go) FAILED: "+format+"\n", args...)
	os.Exit(1)
}

func check(cond bool, format string, args ...any) {
	if !cond {
		failf(format, args...)
	}
}

func main() {
	headers := http.Header{
		"Content-Type":         {"text/plain; charset=utf-8"},
		"Set-Cookie":           {"a=1; Path=/", "b=2; HttpOnly"},
		"X-SP-Request-Id":      {"req_contract"},
		"X-SP-Gateway-Version": {"1.0.0"},
	}
	body := []byte(`{"hello":"world"}`)
	response := sp.NewProxyResponse(sp.ProxyResponseInit{
		StatusCode: 201,
		Headers:    headers,
		Body:       body,
		URL:        "https://example.com/api",
		NodeID:     "node-1",
		ElapsedMs:  12,
	})

	checks := 0
	check(response.StatusCode == 201 && response.Status == 201, "status = %d/%d, want 201", response.StatusCode, response.Status)
	check(response.OK(), "201 must be OK")
	check(response.Header("content-type") == "text/plain; charset=utf-8", "lowercase header lookup failed")
	check(response.Header("CONTENT-TYPE") == "text/plain; charset=utf-8", "uppercase header lookup failed")
	check(response.ContentType() == "text/plain; charset=utf-8", "ContentType()")
	cookies := response.GetSetCookie()
	check(len(cookies) == 2 && cookies[0] == "a=1; Path=/" && cookies[1] == "b=2; HttpOnly", "GetSetCookie = %v", cookies)
	check(len(response.HeaderValues("set-cookie")) == 2, "HeaderValues(set-cookie)")
	values := response.Headers["Set-Cookie"]
	check(len(values) == 2 && values[0] == "a=1; Path=/" && values[1] == "b=2; HttpOnly", "raw Set-Cookie values = %v", values)
	check(response.Text() == `{"hello":"world"}`, "Text() = %q", response.Text())
	var decoded map[string]string
	check(response.JSON(&decoded) == nil && decoded["hello"] == "world", "JSON() = %v", decoded)
	check(string(response.Bytes()) == `{"hello":"world"}`, "Bytes()")
	check(response.URL == "https://example.com/api", "URL = %q", response.URL)
	check(response.RequestID == "req_contract", "RequestID = %q", response.RequestID)
	check(response.GatewayVersion == "1.0.0", "GatewayVersion = %q", response.GatewayVersion)
	check(response.NodeID == "node-1" && response.ElapsedMs == 12, "metadata = %+v", response)
	checks += 14

	binaryBody := []byte{0, 1, 2, 255}
	binary := sp.NewProxyResponse(sp.ProxyResponseInit{
		StatusCode: 404,
		Headers:    http.Header{"content-type": {"application/octet-stream"}},
		Body:       binaryBody,
	})
	check(!binary.OK(), "404 must not be OK")
	check(string(binary.Bytes()) == string(binaryBody), "binary body mismatch: %v", binary.Bytes())
	check(binary.Header("content-type") == "application/octet-stream", "lowercase key input must be canonicalised")
	checks += 3

	err := sp.ErrorFromEnvelope(sp.ErrorEnvelopeInput{
		Code:            "RATE_LIMITED",
		StatusCode:      429,
		Body:            []byte(`{"error":{"code":"RATE_LIMITED","message":"slow down","requestId":"req_429","retryable":true}}`),
		RequestIDHeader: "req_header",
		NodeID:          "node-1",
	})
	var proxyErr *sp.ProxyError
	check(errors.As(error(err), &proxyErr), "ErrorFromEnvelope must return *ProxyError")
	check(errors.Is(err, sp.ErrRateLimited), "RATE_LIMITED must map to ErrRateLimited")
	check(proxyErr.Code == "RATE_LIMITED", "code = %q", proxyErr.Code)
	check(proxyErr.HTTPStatus == 429, "httpStatus = %d", proxyErr.HTTPStatus)
	check(proxyErr.Retryable, "retryable = false, want true")
	check(proxyErr.RequestID == "req_429", "requestId = %q", proxyErr.RequestID)
	check(proxyErr.Message == "slow down", "message = %q", proxyErr.Message)
	check(proxyErr.Exception == sp.ExceptionRateLimited, "exception = %q", proxyErr.Exception)
	check(proxyErr.NodeID == "node-1", "nodeId = %q", proxyErr.NodeID)
	checks += 9

	fmt.Printf("ok response (go): %d checks passed; response wrapper, multi set-cookie headers and error envelope verified\n", checks)
}
