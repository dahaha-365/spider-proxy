package spiderproxy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type scriptedTransport struct {
	mu       sync.Mutex
	requests []TransportRequest
	handler  func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error)
	closed   bool
}

func (s *scriptedTransport) Do(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
	s.mu.Lock()
	index := len(s.requests)
	s.requests = append(s.requests, req)
	handler := s.handler
	s.mu.Unlock()
	if handler == nil {
		return &TransportResponse{StatusCode: 200, Headers: http.Header{}, Body: []byte("ok")}, nil
	}
	return handler(ctx, req, index)
}

func (s *scriptedTransport) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

func (s *scriptedTransport) Requests() []TransportRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TransportRequest, len(s.requests))
	copy(out, s.requests)
	return out
}

func (s *scriptedTransport) RequestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func okTarget(body string, extra http.Header) *TransportResponse {
	headers := http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	for name, values := range extra {
		headers[name] = values
	}
	return &TransportResponse{StatusCode: 200, Headers: headers, Body: []byte(body)}
}

func targetResponseWithStatus(status int, body string) *TransportResponse {
	return &TransportResponse{StatusCode: status, Headers: http.Header{"Content-Type": {"text/plain"}}, Body: []byte(body)}
}

func gatewayErrorResponse(code, message, requestID string) *TransportResponse {
	status := 500
	retryable := false
	if info, ok := ErrorInfo(code); ok {
		status = info.HTTPStatus
		retryable = info.Retryable
	}
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":      code,
			"message":   message,
			"requestId": requestID,
			"retryable": retryable,
		},
	})
	headers := http.Header{
		"X-SP-Error-Code": {code},
		"Content-Type":    {"application/json"},
	}
	if requestID != "" {
		headers.Set("X-SP-Request-Id", requestID)
	}
	return &TransportResponse{StatusCode: status, Headers: headers, Body: body}
}

func defaultTestConfig(extra map[string]any) map[string]any {
	cfg := map[string]any{
		"version": 1,
		"auth":    map[string]any{"keyId": "test-key"},
		"retry":   map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0},
	}
	for key, value := range extra {
		cfg[key] = value
	}
	return cfg
}

func testNode(id, endpoint string) ProxyNode {
	return ProxyNode{ID: id, Endpoint: endpoint, Enabled: true, Weight: 100}
}

func testNodes(ids ...string) []ProxyNode {
	nodes := make([]ProxyNode, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, testNode(id, "https://"+id+".gateway.test"))
	}
	return nodes
}

func newTestClient(t *testing.T, transport Transport, nodes []ProxyNode, extra map[string]any, mutate ...func(*Options)) *SpiderProxy {
	t.Helper()
	opts := Options{
		Config:    defaultTestConfig(extra),
		Nodes:     nodes,
		Secret:    "test-secret",
		Transport: transport,
		Clock:     func() int64 { return 0 },
		Sleeper:   func(time.Duration) {},
	}
	for _, fn := range mutate {
		fn(&opts)
	}
	client, err := NewSpiderProxy(opts)
	if err != nil {
		t.Fatalf("NewSpiderProxy: %v", err)
	}
	return client
}

func decodePayload(t *testing.T, req TransportRequest) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(req.Body, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	return payload
}

var noncePattern = regexp.MustCompile("^[0-9a-f]{32}$")

func verifySignedRequest(t *testing.T, req TransportRequest, secret, keyID string, nowMs int64) map[string]any {
	t.Helper()
	if req.Method != "POST" {
		t.Fatalf("gateway method = %s, want POST", req.Method)
	}
	if req.Path != "/v1/proxy" {
		t.Fatalf("path = %s, want /v1/proxy", req.Path)
	}
	if req.URL != req.Endpoint+"/v1/proxy" {
		t.Fatalf("url = %s, endpoint = %s", req.URL, req.Endpoint)
	}
	if strings.HasSuffix(req.Endpoint, "/") {
		t.Fatalf("endpoint must be trimmed: %q", req.Endpoint)
	}
	if req.NodeID == "" || req.TimeoutMs < 1 {
		t.Fatalf("transport request metadata missing: nodeID=%q timeoutMs=%d", req.NodeID, req.TimeoutMs)
	}
	headers := req.Headers
	if headers["X-SP-Version"] != "1" {
		t.Fatalf("X-SP-Version = %q", headers["X-SP-Version"])
	}
	if headers["X-SP-Key-Id"] != keyID {
		t.Fatalf("X-SP-Key-Id = %q, want %q", headers["X-SP-Key-Id"], keyID)
	}
	if headers["X-SP-Timestamp"] != strconv.FormatInt(nowMs/1000, 10) {
		t.Fatalf("X-SP-Timestamp = %q, want %d", headers["X-SP-Timestamp"], nowMs/1000)
	}
	if !noncePattern.MatchString(headers["X-SP-Nonce"]) {
		t.Fatalf("X-SP-Nonce = %q", headers["X-SP-Nonce"])
	}
	expectedHash := ComputeContentSHA256(req.Body)
	if headers["X-SP-Content-SHA256"] != expectedHash {
		t.Fatalf("X-SP-Content-SHA256 = %q, want %q", headers["X-SP-Content-SHA256"], expectedHash)
	}
	canonical := CanonicalRequest("POST", "/v1/proxy", headers["X-SP-Timestamp"], headers["X-SP-Nonce"], expectedHash)
	if !VerifySignature(secret, canonical, headers["X-SP-Signature"]) {
		t.Fatalf("signature does not verify for node %s", req.NodeID)
	}
	if headers["Content-Type"] != "application/json" {
		t.Fatalf("Content-Type = %q", headers["Content-Type"])
	}
	return decodePayload(t, req)
}

func payloadOptionsMap(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	options, ok := payload["options"].(map[string]any)
	if !ok {
		t.Fatalf("payload options missing: %v", payload)
	}
	return options
}

func asInt(t *testing.T, value any) int {
	t.Helper()
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("value %v is not a number", value)
	}
	return int(number)
}

func asBool(t *testing.T, value any) bool {
	t.Helper()
	flag, ok := value.(bool)
	if !ok {
		t.Fatalf("value %v is not a bool", value)
	}
	return flag
}

func payloadBodyBytes(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	raw, present := payload["body"]
	if !present {
		t.Fatalf("payload missing body key: %v", payload)
	}
	if raw == nil {
		return nil
	}
	bodyMap, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("payload body is not an object: %v", raw)
	}
	if bodyMap["encoding"] != "base64" {
		t.Fatalf("body encoding = %v", bodyMap["encoding"])
	}
	text, ok := bodyMap["data"].(string)
	if !ok {
		t.Fatalf("body data is not a string: %v", bodyMap["data"])
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatalf("body base64: %v", err)
	}
	return decoded
}

func payloadHeadersMap(t *testing.T, payload map[string]any) map[string]string {
	t.Helper()
	raw, ok := payload["headers"].(map[string]any)
	if !ok {
		t.Fatalf("payload headers missing: %v", payload)
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		text, ok := value.(string)
		if !ok {
			t.Fatalf("header %s is not a string: %v", key, value)
		}
		out[key] = text
	}
	return out
}

func TestClientSignsPayloadAndParsesTargetResponse(t *testing.T) {
	transport := &scriptedTransport{}
	transport.handler = func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		payload := verifySignedRequest(t, req, "test-secret", "test-key", 0)
		if payload["url"] != "https://example.com/page" {
			t.Fatalf("payload url = %v", payload["url"])
		}
		if payload["method"] != "GET" {
			t.Fatalf("payload method = %v", payload["method"])
		}
		if headers := payloadHeadersMap(t, payload); len(headers) != 0 {
			t.Fatalf("payload headers = %v, want {}", headers)
		}
		if payloadBodyBytes(t, payload) != nil {
			t.Fatal("GET without body must send null body")
		}
		options := payloadOptionsMap(t, payload)
		if asInt(t, options["timeoutMs"]) != 24000 {
			t.Fatalf("payload timeoutMs = %v, want clamped 24000", options["timeoutMs"])
		}
		if !asBool(t, options["followRedirects"]) || asInt(t, options["maxRedirects"]) != 5 || asInt(t, options["maxResponseBytes"]) != 4194304 {
			t.Fatalf("payload options = %v", options)
		}
		return &TransportResponse{
			StatusCode: 200,
			Headers: http.Header{
				"Content-Type":         {"text/plain; charset=utf-8"},
				"Set-Cookie":           {"a=1; Path=/", "b=2; HttpOnly"},
				"X-SP-Request-Id":      {"req_1"},
				"X-SP-Gateway-Version": {"1.0.0"},
			},
			Body: []byte("hello from target"),
		}, nil
	}
	client := newTestClient(t, transport, []ProxyNode{testNode("a", "https://a.gateway.test/")}, nil)

	resp, err := client.Get(context.Background(), "https://example.com/page")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if resp.StatusCode != 200 || resp.Status != 200 || !resp.OK() {
		t.Fatalf("status = %d/%d ok=%v", resp.StatusCode, resp.Status, resp.OK())
	}
	if resp.Text() != "hello from target" {
		t.Fatalf("Text() = %q", resp.Text())
	}
	if string(resp.Bytes()) != "hello from target" {
		t.Fatalf("Bytes() = %q", resp.Bytes())
	}
	if resp.ContentType() != "text/plain; charset=utf-8" {
		t.Fatalf("ContentType() = %q", resp.ContentType())
	}
	if resp.Header("content-type") != "text/plain; charset=utf-8" || resp.Header("CONTENT-TYPE") != "text/plain; charset=utf-8" {
		t.Fatalf("Header lookup is not case-insensitive: %q", resp.Header("content-type"))
	}
	if cookies := resp.GetSetCookie(); len(cookies) != 2 || cookies[0] != "a=1; Path=/" || cookies[1] != "b=2; HttpOnly" {
		t.Fatalf("GetSetCookie() = %v", cookies)
	}
	if values := resp.HeaderValues("set-cookie"); len(values) != 2 {
		t.Fatalf("HeaderValues(set-cookie) = %v", values)
	}
	if resp.URL != "https://example.com/page" || resp.RequestID != "req_1" || resp.GatewayVersion != "1.0.0" || resp.NodeID != "a" || resp.ElapsedMs != 0 {
		t.Fatalf("response metadata = %+v", resp)
	}
	requests := transport.Requests()
	if len(requests) != 1 {
		t.Fatalf("transport requests = %d, want 1", len(requests))
	}
	if requests[0].Endpoint != "https://a.gateway.test" {
		t.Fatalf("trailing slash not trimmed: %q", requests[0].Endpoint)
	}
	stats := client.Stats()
	if stats.Requests != 1 || stats.Successes != 1 || stats.Failures != 0 || stats.Attempts != 1 || stats.Retries != 0 || stats.GatewayErrors != 0 || stats.TargetErrors != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	health := client.Health()
	if len(health) != 1 || health[0].NodeID != "a" || health[0].Requests != 1 || health[0].Successes != 1 || health[0].State != StateHealthy {
		t.Fatalf("health = %+v", health)
	}
	// Lowercase header keys returned by a transport are canonicalised.
	lowerTransport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		return &TransportResponse{
			StatusCode: 200,
			Headers: http.Header{
				"content-type":    {"application/json"},
				"set-cookie":      {"c=3"},
				"x-sp-request-id": {"req_lower"},
			},
			Body: []byte("{\"hello\":\"world\"}"),
		}, nil
	}}
	lowerClient := newTestClient(t, lowerTransport, testNodes("a"), nil)
	lowerResp, err := lowerClient.Get(context.Background(), "https://example.com")
	if err != nil {
		t.Fatalf("lowercase headers Get: %v", err)
	}
	if lowerResp.Header("Content-Type") != "application/json" || len(lowerResp.GetSetCookie()) != 1 || lowerResp.RequestID != "req_lower" {
		t.Fatalf("lowercase headers not canonicalised: %+v", lowerResp)
	}
	var decoded map[string]string
	if err := lowerResp.JSON(&decoded); err != nil || decoded["hello"] != "world" {
		t.Fatalf("JSON() = %v, %v", decoded, err)
	}
}

func TestClientPayloadBodyAndOptions(t *testing.T) {
	var payloads []map[string]any
	transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		payloads = append(payloads, verifySignedRequest(t, req, "test-secret", "test-key", 0))
		return okTarget("done", nil), nil
	}}
	client := newTestClient(t, transport, testNodes("a"), nil)

	// Raw POST body with headers, query and option clamping.
	resp, err := client.Post(context.Background(), "https://example.com/search?existing=1&override=no", []byte("raw"),
		WithHeader("X-Custom", "Value"),
		WithHeader("COOKIE", "a=1"),
		WithFollowRedirects(false),
		WithMaxRedirects(9),
		WithMaxResponseBytes(0),
		WithQuery(map[string]string{"q": "go", "override": "yes"}),
	)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	payload := payloads[0]
	if payload["method"] != "POST" {
		t.Fatalf("method = %v", payload["method"])
	}
	headers := payloadHeadersMap(t, payload)
	if headers["x-custom"] != "Value" || headers["cookie"] != "a=1" || len(headers) != 2 {
		t.Fatalf("headers = %v", headers)
	}
	if body := payloadBodyBytes(t, payload); string(body) != "raw" {
		t.Fatalf("body = %q, want raw", body)
	}
	options := payloadOptionsMap(t, payload)
	if asBool(t, options["followRedirects"]) || asInt(t, options["maxRedirects"]) != 5 || asInt(t, options["maxResponseBytes"]) != 1 {
		t.Fatalf("clamped options = %v", options)
	}
	parsedURL, err := url.Parse(resp.URL)
	if err != nil {
		t.Fatalf("response URL: %v", err)
	}
	query := parsedURL.Query()
	if query.Get("existing") != "1" || query.Get("override") != "yes" || query.Get("q") != "go" {
		t.Fatalf("query = %v", query)
	}
	if payload["url"] != resp.URL {
		t.Fatalf("signed url %v != response url %s", payload["url"], resp.URL)
	}

	// JSON body via Post(nil, WithJSON) uses compact JSON encoding.
	if _, err := client.Post(context.Background(), "https://example.com/api", nil, WithJSON(map[string]any{"hello": "wörld"})); err != nil {
		t.Fatalf("Post JSON: %v", err)
	}
	jsonBody := payloadBodyBytes(t, payloads[1])
	if string(jsonBody) != "{\"hello\":\"wörld\"}" {
		t.Fatalf("json body = %s", jsonBody)
	}

	// Binary body.
	if _, err := client.Put(context.Background(), "https://example.com/bin", []byte{0, 1, 2, 255}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if body := payloadBodyBytes(t, payloads[2]); string(body) != "\x00\x01\x02\xff" {
		t.Fatalf("binary body = %v", body)
	}
	if payloads[2]["method"] != "PUT" {
		t.Fatalf("Put method = %v", payloads[2]["method"])
	}
	if _, err := client.Patch(context.Background(), "https://example.com/bin", []byte("p"), WithMaxResponseBytes(99999999)); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if payloads[3]["method"] != "PATCH" || asInt(t, payloadOptionsMap(t, payloads[3])["maxResponseBytes"]) != 4194304 {
		t.Fatalf("Patch payload = %v", payloads[3])
	}
	if _, err := client.Delete(context.Background(), "https://example.com/x"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if payloads[4]["method"] != "DELETE" {
		t.Fatalf("Delete method = %v", payloads[4]["method"])
	}
	if _, err := client.Head(context.Background(), "https://example.com/x"); err != nil {
		t.Fatalf("Head: %v", err)
	}
	if payloads[5]["method"] != "HEAD" {
		t.Fatalf("Head method = %v", payloads[5]["method"])
	}

	// WithJSON(nil) serialises JSON null; WithBody(nil) sends a null body.
	if _, err := client.Request(context.Background(), "POST", "https://example.com/n", WithJSON(nil)); err != nil {
		t.Fatalf("WithJSON(nil): %v", err)
	}
	if body := payloadBodyBytes(t, payloads[6]); string(body) != "null" {
		t.Fatalf("WithJSON(nil) body = %q", body)
	}
	if _, err := client.Request(context.Background(), "POST", "https://example.com/n", WithBody(nil)); err != nil {
		t.Fatalf("WithBody(nil): %v", err)
	}
	if payloads[7]["body"] != nil {
		t.Fatalf("WithBody(nil) should send null body, got %v", payloads[7]["body"])
	}
	// WithBody([]byte{}) is a present empty body.
	if _, err := client.Request(context.Background(), "POST", "https://example.com/n", WithBody([]byte{})); err != nil {
		t.Fatalf("WithBody(empty): %v", err)
	}
	rawBody, present := payloads[8]["body"].(map[string]any)
	if !present || rawBody["data"] != "" {
		t.Fatalf("empty body payload = %v", payloads[8]["body"])
	}

	// Post body argument yields to explicit options; later options win.
	if _, err := client.Post(context.Background(), "https://example.com/x", []byte("arg"), WithBody([]byte("opt"))); err != nil {
		t.Fatalf("Post option precedence: %v", err)
	}
	if body := payloadBodyBytes(t, payloads[9]); string(body) != "opt" {
		t.Fatalf("option body should win: %q", body)
	}
	if _, err := client.Post(context.Background(), "https://example.com/x", []byte("arg"), WithJSON(map[string]int{"a": 1})); err != nil {
		t.Fatalf("Post JSON precedence: %v", err)
	}
	if body := payloadBodyBytes(t, payloads[10]); string(body) != "{\"a\":1}" {
		t.Fatalf("JSON option should win: %q", body)
	}
	// Post(nil) sends no body.
	if _, err := client.Post(context.Background(), "https://example.com/x", nil); err != nil {
		t.Fatalf("Post nil: %v", err)
	}
	if payloads[11]["body"] != nil {
		t.Fatalf("Post(nil) body = %v", payloads[11]["body"])
	}
	// WithMaxRedirects lower clamp.
	if _, err := client.Get(context.Background(), "https://example.com/x", WithMaxRedirects(-2), WithTimeoutMs(1000)); err != nil {
		t.Fatalf("Get clamp: %v", err)
	}
	if asInt(t, payloadOptionsMap(t, payloads[12])["maxRedirects"]) != 0 {
		t.Fatalf("maxRedirects clamp = %v", payloadOptionsMap(t, payloads[12])["maxRedirects"])
	}
	if asInt(t, payloadOptionsMap(t, payloads[12])["timeoutMs"]) != 1000 {
		t.Fatalf("timeoutMs = %v", payloadOptionsMap(t, payloads[12])["timeoutMs"])
	}
}

func TestClientBinaryTargetResponse(t *testing.T) {
	binaryBody := []byte{0, 1, 2, 255, 128, 64}
	transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		return &TransportResponse{
			StatusCode: 200,
			Headers:    http.Header{"Content-Type": {"application/octet-stream"}, "Content-Length": {"6"}},
			Body:       binaryBody,
		}, nil
	}}
	client := newTestClient(t, transport, testNodes("a"), nil)
	resp, err := client.Get(context.Background(), "https://example.com/blob")
	if err != nil {
		t.Fatalf("binary Get: %v", err)
	}
	if !resp.OK() || resp.ContentType() != "application/octet-stream" {
		t.Fatalf("binary response metadata = %+v", resp)
	}
	if string(resp.Bytes()) != string(binaryBody) {
		t.Fatalf("binary body = %v, want %v", resp.Bytes(), binaryBody)
	}
	if len(resp.Body) != len(binaryBody) || resp.Body[3] != 255 {
		t.Fatalf("Body field = %v", resp.Body)
	}
}

func TestClientGatewayErrorMappingAllCodes(t *testing.T) {
	var file errorVectorFile
	readJSONFile(t, repoPath(t, "packages", "protocol", "test-vectors", "errors.json"), &file)
	for _, entry := range file.Errors {
		t.Run(entry.Code, func(t *testing.T) {
			transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
				return gatewayErrorResponse(entry.Code, "msg for "+entry.Code, "req-"+entry.Code), nil
			}}
			extra := map[string]any{"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1}}
			client := newTestClient(t, transport, testNodes("a"), extra)

			resp, err := client.Get(context.Background(), "https://example.com/resource")
			if err == nil || resp != nil {
				t.Fatalf("expected error, got resp=%v err=%v", resp, err)
			}
			var proxyErr *ProxyError
			if !errors.As(err, &proxyErr) {
				t.Fatalf("error is not *ProxyError: %T %v", err, err)
			}
			if proxyErr.Code != entry.Code || proxyErr.Exception != entry.Exception {
				t.Fatalf("code/exception = %s/%s, want %s/%s", proxyErr.Code, proxyErr.Exception, entry.Code, entry.Exception)
			}
			if proxyErr.HTTPStatus != entry.HTTPStatus || proxyErr.Retryable != entry.Retryable || proxyErr.CanRetry != entry.CanRetry || proxyErr.CanSwitchNode != entry.CanSwitchNode {
				t.Fatalf("metadata = %+v, want %+v", proxyErr, entry)
			}
			if proxyErr.RequestID != "req-"+entry.Code || proxyErr.Message != "msg for "+entry.Code || proxyErr.NodeID != "a" {
				t.Fatalf("requestId/message/nodeId = %q/%q/%q", proxyErr.RequestID, proxyErr.Message, proxyErr.NodeID)
			}
			target := sentinelForException(entry.Exception)
			if !errors.Is(err, target) {
				t.Fatalf("errors.Is(err, sentinel %s) = false", entry.Exception)
			}
			if transport.RequestCount() != 1 {
				t.Fatalf("transport calls = %d, want 1", transport.RequestCount())
			}
			stats := client.Stats()
			if stats.Requests != 1 || stats.GatewayErrors != 1 || stats.Failures != 1 || stats.Attempts != 1 || stats.Retries != 0 || stats.Successes != 0 {
				t.Fatalf("stats = %+v", stats)
			}
			health := client.Health()[0]
			if IsNonHealthErrorCode(entry.Code) {
				if health.Requests != 0 || health.Failures != 0 || health.Successes != 0 {
					t.Fatalf("non-health code changed node health: %+v", health)
				}
			} else if health.Requests != 1 || health.Failures != 1 || health.Successes != 0 {
				t.Fatalf("health-impacting code did not record failure: %+v", health)
			}
		})
	}
}

func TestClientUnknownGatewayErrorAndMissingEnvelope(t *testing.T) {
	transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		return &TransportResponse{
			StatusCode: 502,
			Headers:    http.Header{"X-SP-Error-Code": {"FUTURE_CODE"}, "X-SP-Request-Id": {"req_future"}},
			Body:       []byte(`{"error":{"code":"FUTURE_CODE","message":"future failure","retryable":true}}`),
		}, nil
	}}
	extra := map[string]any{"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1}}
	client := newTestClient(t, transport, testNodes("a"), extra)
	_, err := client.Get(context.Background(), "https://example.com")
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) {
		t.Fatalf("err = %v", err)
	}
	if proxyErr.Code != "FUTURE_CODE" || proxyErr.Exception != ExceptionGateway || !proxyErr.Retryable || proxyErr.HTTPStatus != 502 || proxyErr.Message != "future failure" || proxyErr.RequestID != "req_future" {
		t.Fatalf("unknown code error = %+v", proxyErr)
	}
	if !errors.Is(err, ErrGateway) {
		t.Fatal("unknown gateway code must map to ErrGateway")
	}

	// Header code with invalid envelope JSON: defaults to the code as message.
	noBody := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		return &TransportResponse{StatusCode: 500, Headers: http.Header{"x-sp-error-code": {"GATEWAY_INTERNAL_ERROR"}}, Body: []byte("oops")}, nil
	}}
	clientNoBody := newTestClient(t, noBody, testNodes("a"), extra)
	_, err = clientNoBody.Get(context.Background(), "https://example.com")
	if !errors.As(err, &proxyErr) || proxyErr.Code != CodeGatewayInternalError || proxyErr.Message != CodeGatewayInternalError || proxyErr.RequestID != "" {
		t.Fatalf("envelope-less error = %+v", proxyErr)
	}
}

func TestClientTargetResponsesAndRetryRules(t *testing.T) {
	t.Run("404-is-target-response", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return targetResponseWithStatus(404, "missing"), nil
		}}
		client := newTestClient(t, transport, testNodes("a"), nil)
		resp, err := client.Get(context.Background(), "https://example.com/missing")
		if err != nil {
			t.Fatalf("404 must not be an error: %v", err)
		}
		if resp.StatusCode != 404 || resp.OK() || resp.Text() != "missing" {
			t.Fatalf("resp = %+v", resp)
		}
		if transport.RequestCount() != 1 || client.Stats().Retries != 0 {
			t.Fatalf("404 must not retry")
		}
	})

	t.Run("GET-503-retries-across-nodes", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return targetResponseWithStatus(503, "unavailable"), nil
			}
			return okTarget("recovered", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if resp.StatusCode != 200 || resp.Text() != "recovered" || resp.NodeID != "b" {
			t.Fatalf("resp = %+v", resp)
		}
		requests := transport.Requests()
		if len(requests) != 2 || requests[0].NodeID != "a" || requests[1].NodeID != "b" {
			t.Fatalf("node sequence = %v", []string{requests[0].NodeID, requests[1].NodeID})
		}
		stats := client.Stats()
		if stats.TargetErrors != 1 || stats.Retries != 1 || stats.Attempts != 2 || stats.Successes != 1 || stats.Requests != 1 || stats.Failures != 0 {
			t.Fatalf("stats = %+v", stats)
		}
		health := client.Health()
		if health[0].Requests != 1 || health[0].Failures != 1 || health[1].Requests != 1 || health[1].Successes != 1 {
			t.Fatalf("health = %+v", health)
		}
	})

	t.Run("POST-503-no-retry", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return targetResponseWithStatus(503, "busy"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Post(context.Background(), "https://example.com/", []byte("x"))
		if err != nil {
			t.Fatalf("Post: %v", err)
		}
		if resp.StatusCode != 503 || resp.Text() != "busy" {
			t.Fatalf("resp = %+v", resp)
		}
		if transport.RequestCount() != 1 || client.Stats().Retries != 0 || client.Stats().TargetErrors != 1 {
			t.Fatalf("POST must not retry: calls=%d stats=%+v", transport.RequestCount(), client.Stats())
		}
	})

	t.Run("POST-idempotent-503-retries", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return targetResponseWithStatus(503, "busy"), nil
			}
			return okTarget("ok", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Post(context.Background(), "https://example.com/", []byte("x"), WithIdempotent(true))
		if err != nil {
			t.Fatalf("Post idempotent: %v", err)
		}
		if resp.StatusCode != 200 || resp.NodeID != "b" {
			t.Fatalf("resp = %+v", resp)
		}
		requests := transport.Requests()
		if len(requests) != 2 || requests[0].NodeID != "a" || requests[1].NodeID != "b" {
			t.Fatalf("node sequence = %d", len(requests))
		}
		// Replay safety: the body is identical across attempts.
		if string(payloadBodyBytes(t, decodePayload(t, requests[0]))) != "x" || string(payloadBodyBytes(t, decodePayload(t, requests[1]))) != "x" {
			t.Fatal("replayed POST body differs")
		}
	})

	t.Run("GET-404-no-retry", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return targetResponseWithStatus(404, "no"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), nil)
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil || resp.StatusCode != 404 {
			t.Fatalf("404: resp=%v err=%v", resp, err)
		}
		if transport.RequestCount() != 1 || client.Stats().Retries != 0 {
			t.Fatal("404 must not retry")
		}
	})

	t.Run("HEAD-503-retries", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return targetResponseWithStatus(503, ""), nil
			}
			return &TransportResponse{StatusCode: 200, Headers: http.Header{}, Body: nil}, nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Head(context.Background(), "https://example.com/")
		if err != nil || resp.StatusCode != 200 || resp.NodeID != "b" {
			t.Fatalf("HEAD retry: resp=%v err=%v", resp, err)
		}
	})

	t.Run("GET-429-retries", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return targetResponseWithStatus(429, "slow down"), nil
			}
			return okTarget("ok", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil || resp.StatusCode != 200 || transport.RequestCount() != 2 {
			t.Fatalf("429 retry: resp=%v err=%v calls=%d", resp, err, transport.RequestCount())
		}
	})
}

func TestClientGatewayRetryAndTransportErrors(t *testing.T) {
	t.Run("gateway-error-retries-with-fresh-signature", func(t *testing.T) {
		transport := &scriptedTransport{}
		transport.handler = func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			verifySignedRequest(t, req, "test-secret", "test-key", 0)
			if index == 0 {
				return gatewayErrorResponse(CodeTargetConnectFailed, "cannot connect", "req_0"), nil
			}
			return okTarget("fine", nil), nil
		}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil || resp.StatusCode != 200 || resp.NodeID != "b" {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		requests := transport.Requests()
		if len(requests) != 2 || requests[0].NodeID != "a" || requests[1].NodeID != "b" {
			t.Fatalf("node sequence len=%d", len(requests))
		}
		if requests[0].Headers["X-SP-Nonce"] == requests[1].Headers["X-SP-Nonce"] {
			t.Fatal("each attempt must use a fresh nonce")
		}
		stats := client.Stats()
		if stats.GatewayErrors != 1 || stats.Retries != 1 || stats.Attempts != 2 || stats.Successes != 1 || stats.Failures != 0 {
			t.Fatalf("stats = %+v", stats)
		}
		health := client.Health()
		if health[0].Failures != 1 || health[0].Successes != 0 || health[1].Successes != 1 {
			t.Fatalf("health = %+v", health)
		}
	})

	t.Run("transport-error-maps-to-gateway-error-and-retries", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return nil, errors.New("dial tcp 127.0.0.1:443: connect: connection refused")
			}
			return okTarget("ok", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Get(context.Background(), "https://example.com/")
		if err != nil || resp.NodeID != "b" {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		stats := client.Stats()
		if stats.GatewayErrors != 1 || stats.Retries != 1 || stats.Attempts != 2 || stats.Successes != 1 {
			t.Fatalf("stats = %+v", stats)
		}
		health := client.Health()
		if health[0].Requests != 1 || health[0].Failures != 1 {
			t.Fatalf("transport error must record failure: %+v", health[0])
		}
	})

	t.Run("transport-error-single-attempt", func(t *testing.T) {
		cause := errors.New("dial tcp: connection refused")
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return nil, cause
		}}
		client := newTestClient(t, transport, testNodes("a"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) {
			t.Fatalf("err = %v", err)
		}
		if proxyErr.Code != CodeGatewayInternalError || proxyErr.Exception != ExceptionGateway || proxyErr.HTTPStatus != 500 || !proxyErr.Retryable || proxyErr.NodeID != "a" {
			t.Fatalf("transport error = %+v", proxyErr)
		}
		if !errors.Is(err, ErrGateway) || !errors.Is(err, cause) {
			t.Fatalf("errors.Is gateway=%v cause=%v", errors.Is(err, ErrGateway), errors.Is(err, cause))
		}
		if !strings.Contains(proxyErr.Message, "Gateway request failed: dial tcp") {
			t.Fatalf("message = %q", proxyErr.Message)
		}
		stats := client.Stats()
		if stats.GatewayErrors != 1 || stats.Failures != 1 || stats.Attempts != 1 {
			t.Fatalf("stats = %+v", stats)
		}
	})

	t.Run("transport-returning-proxy-error-passes-through", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return nil, CreateErrorFromCode(CodeTargetDNSFailed, "dns exploded")
		}}
		client := newTestClient(t, transport, testNodes("a"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeTargetDNSFailed || proxyErr.NodeID != "a" || !errors.Is(err, ErrUpstream) {
			t.Fatalf("proxy error passthrough = %+v", proxyErr)
		}
	})

	t.Run("transport-nil-response-is-gateway-error", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return nil, nil
		}}
		client := newTestClient(t, transport, testNodes("a"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
		})
		_, err := client.Get(context.Background(), "https://example.com/")
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeGatewayInternalError || proxyErr.NodeID != "a" {
			t.Fatalf("nil response error = %+v", proxyErr)
		}
	})

	t.Run("POST-transport-error-no-retry", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return nil, errors.New("boom")
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		_, err := client.Post(context.Background(), "https://example.com/", []byte("x"))
		if !errors.Is(err, ErrGateway) || transport.RequestCount() != 1 || client.Stats().Retries != 0 {
			t.Fatalf("POST transport error: err=%v calls=%d stats=%+v", err, transport.RequestCount(), client.Stats())
		}
	})

	t.Run("POST-transport-error-idempotent-retries", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			if index == 0 {
				return nil, errors.New("boom")
			}
			return okTarget("ok", nil), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		resp, err := client.Post(context.Background(), "https://example.com/", []byte("x"), WithIdempotent(true))
		if err != nil || resp.NodeID != "b" {
			t.Fatalf("idempotent POST transport retry: resp=%v err=%v", resp, err)
		}
	})

	t.Run("POST-gateway-error-no-retry", func(t *testing.T) {
		transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
			return gatewayErrorResponse(CodeTargetConnectFailed, "cannot connect", "req_x"), nil
		}}
		client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
			"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
		})
		_, err := client.Post(context.Background(), "https://example.com/", []byte("x"))
		if !errors.Is(err, ErrUpstream) || transport.RequestCount() != 1 || client.Stats().Retries != 0 {
			t.Fatalf("POST gateway error: err=%v calls=%d", err, transport.RequestCount())
		}
	})
}

func TestClientNoRetryOnNonRetryableGatewayErrors(t *testing.T) {
	nonRetryable := []string{
		CodeAuthFailed, CodeAuthTimestampExpired, CodeInvalidRequest, CodeInvalidURL,
		CodeSSRFBlocked, CodeUnsupportedMethod, CodeRequestTooLarge, CodeResponseTooLarge,
		CodeTargetTLSFailed, CodeTargetRedirectBlocked, CodeLegacyDisabled,
	}
	for _, code := range nonRetryable {
		t.Run(code, func(t *testing.T) {
			transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
				return gatewayErrorResponse(code, "rejected", "req_nr"), nil
			}}
			client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
				"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
			})
			_, err := client.Get(context.Background(), "https://example.com/")
			var proxyErr *ProxyError
			if !errors.As(err, &proxyErr) || proxyErr.Code != code {
				t.Fatalf("err = %v", err)
			}
			if transport.RequestCount() != 1 {
				t.Fatalf("%s retried: calls=%d", code, transport.RequestCount())
			}
			stats := client.Stats()
			if stats.GatewayErrors != 1 || stats.Retries != 0 || stats.Attempts != 1 || stats.Failures != 1 {
				t.Fatalf("stats = %+v", stats)
			}
			health := client.Health()[0]
			if IsNonHealthErrorCode(code) && health.Requests != 0 {
				t.Fatalf("%s must not affect health: %+v", code, health)
			}
			if !IsNonHealthErrorCode(code) && health.Failures != 1 {
				t.Fatalf("%s must record a node failure: %+v", code, health)
			}
		})
	}
}

func TestClientMaxAttemptsCapAndRetryConfig(t *testing.T) {
	transport := &scriptedTransport{handler: func(ctx context.Context, req TransportRequest, index int) (*TransportResponse, error) {
		return gatewayErrorResponse(CodeTargetConnectFailed, "cannot connect", "req_cap"), nil
	}}
	client := newTestClient(t, transport, testNodes("a", "b"), map[string]any{
		"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 2},
	}, func(o *Options) {
		o.MaxRetries = intPtr(5)
	})
	_, err := client.Get(context.Background(), "https://example.com/")
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v", err)
	}
	if transport.RequestCount() != 2 {
		t.Fatalf("attempts = %d, want min(1+5, 2)=2", transport.RequestCount())
	}
	stats := client.Stats()
	if stats.Retries != 1 || stats.Attempts != 2 || stats.GatewayErrors != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	requests := transport.Requests()
	if requests[0].NodeID != "a" || requests[1].NodeID != "b" {
		t.Fatalf("node sequence = %s,%s", requests[0].NodeID, requests[1].NodeID)
	}
}

func TestClientCloseBehaviour(t *testing.T) {
	transport := &scriptedTransport{}
	client := newTestClient(t, transport, testNodes("a"), nil)
	if _, err := client.Get(context.Background(), "https://example.com/"); err != nil {
		t.Fatalf("Get before close: %v", err)
	}
	statsBefore := client.Stats()
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !transport.closed {
		t.Fatal("transport Close not called")
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	for name, call := range map[string]func() (*ProxyResponse, error){
		"Get": func() (*ProxyResponse, error) { return client.Get(context.Background(), "https://example.com/") },
		"Post": func() (*ProxyResponse, error) {
			return client.Post(context.Background(), "https://example.com/", []byte("x"))
		},
		"Request": func() (*ProxyResponse, error) {
			return client.Request(context.Background(), "DELETE", "https://example.com/")
		},
	} {
		_, err := call()
		if err == nil {
			t.Fatalf("%s after close returned nil error", name)
		}
		if !errors.Is(err, ErrClientClosed) {
			t.Fatalf("%s after close err = %v, want ErrClientClosed", name, err)
		}
		var proxyErr *ProxyError
		if !errors.As(err, &proxyErr) || proxyErr.Code != CodeClientClosed || proxyErr.HTTPStatus != 0 || proxyErr.Exception != ExceptionSpiderProxy {
			t.Fatalf("%s closed error = %+v", name, proxyErr)
		}
	}
	if transport.RequestCount() != 1 {
		t.Fatalf("transport called after close: %d", transport.RequestCount())
	}
	if after := client.Stats(); after != statsBefore {
		t.Fatalf("stats changed after close: %+v -> %+v", statsBefore, after)
	}

	// Default HTTP transport close is safe even without any request.
	defaultClient, err := NewSpiderProxy(Options{
		Config: defaultTestConfig(nil),
		Nodes:  []ProxyNode{testNode("a", "https://a.gateway.test")},
		Secret: "test-secret",
	})
	if err != nil {
		t.Fatalf("default client: %v", err)
	}
	if err := defaultClient.Close(); err != nil {
		t.Fatalf("default Close: %v", err)
	}
	if err := defaultClient.Close(); err != nil {
		t.Fatalf("default second Close: %v", err)
	}
}

func TestClientInvalidInputsAndConstructorErrors(t *testing.T) {
	transport := &scriptedTransport{}
	client := newTestClient(t, transport, testNodes("a"), nil)

	// Unsupported method.
	_, err := client.Request(context.Background(), "TRACE", "https://example.com/")
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) || proxyErr.Code != CodeUnsupportedMethod || proxyErr.Exception != ExceptionInvalidRequest || proxyErr.HTTPStatus != 405 {
		t.Fatalf("unsupported method error = %+v", proxyErr)
	}
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("UNSUPPORTED_METHOD must map to ErrInvalidRequest")
	}
	// Invalid URLs.
	for _, rawURL := range []string{"", "not-a-url", "ftp://example.com/x", "http://", "https://", "mailto:a@example.com"} {
		_, err := client.Get(context.Background(), rawURL)
		var urlErr *ProxyError
		if !errors.As(err, &urlErr) || urlErr.Code != CodeInvalidURL || urlErr.Exception != ExceptionInvalidRequest || urlErr.HTTPStatus != 400 {
			t.Fatalf("URL %q error = %+v", rawURL, urlErr)
		}
	}
	// Unserialisable JSON body.
	_, err = client.Post(context.Background(), "https://example.com/", nil, WithJSON(func() {}))
	if !errors.As(err, &proxyErr) || proxyErr.Code != CodeInvalidRequest || proxyErr.Exception != ExceptionInvalidRequest || proxyErr.HTTPStatus != 400 {
		t.Fatalf("unserialisable JSON error = %+v", proxyErr)
	}
	// Invalid request option values.
	for name, opt := range map[string]RequestOption{
		"strategy":   WithStrategy(Strategy("warp_speed")),
		"timeout0":   WithTimeoutMs(0),
		"timeoutneg": WithTimeout(-time.Second),
		"maxRetries": WithMaxRetries(-1),
	} {
		_, err := client.Get(context.Background(), "https://example.com/", opt)
		if !errors.Is(err, ErrConfigError) {
			t.Fatalf("%s err = %v, want ErrConfigError", name, err)
		}
	}
	if transport.RequestCount() != 0 {
		t.Fatalf("invalid inputs reached the transport %d times", transport.RequestCount())
	}
	if stats := client.Stats(); stats.Requests != 0 || stats.Failures != 0 || stats.Attempts != 0 {
		t.Fatalf("invalid inputs changed stats: %+v", stats)
	}

	// Constructor validation.
	base := func() Options {
		return Options{Config: defaultTestConfig(nil), Nodes: testNodes("a"), Secret: "test-secret", Transport: &scriptedTransport{}}
	}
	invalid := map[string]func(*Options){
		"bad-strategy":  func(o *Options) { o.Strategy = Strategy("fast") },
		"small-timeout": func(o *Options) { o.TimeoutMs = 50 },
		"neg-retries":   func(o *Options) { o.MaxRetries = intPtr(-1) },
		"bad-node-url": func(o *Options) {
			o.Nodes = []ProxyNode{{ID: "a", Endpoint: "not-a-url", Enabled: true, Weight: 100}}
		},
		"duplicate-nodes": func(o *Options) {
			o.Nodes = []ProxyNode{testNode("a", "https://a.test"), testNode("a", "https://b.test")}
		},
		"bad-config-type": func(o *Options) { o.Config = "nope" },
		"bad-config-version": func(o *Options) {
			o.Config = map[string]any{"version": 2, "auth": map[string]any{"keyId": "k"}}
		},
		"bad-policies-version": func(o *Options) {
			o.Policies = &PoliciesConfig{Version: 2, Policies: []PolicyEntry{{Domain: "example.com"}}}
		},
		"bad-policies-entry": func(o *Options) {
			o.Policies = &PoliciesConfig{Version: 1, Policies: []PolicyEntry{{Domain: ""}}}
		},
		"bad-node-weight": func(o *Options) {
			o.Nodes = []ProxyNode{{ID: "a", Endpoint: "https://a.test", Enabled: true, Weight: 5000}}
		},
	}
	for name, mutate := range invalid {
		t.Run(name, func(t *testing.T) {
			opts := base()
			mutate(&opts)
			if _, err := NewSpiderProxy(opts); err == nil || !errors.Is(err, ErrConfigError) {
				t.Fatalf("expected ConfigError, got %v", err)
			}
		})
	}

	// Missing secret is a construction-time ConfigError.
	t.Setenv("SPIDER_PROXY_SECRET", "")
	_, err = NewSpiderProxy(Options{Config: defaultTestConfig(nil), Nodes: testNodes("a"), Transport: &scriptedTransport{}})
	if !errors.Is(err, ErrConfigError) {
		t.Fatalf("missing secret err = %v, want ErrConfigError", err)
	}
	if !strings.Contains(err.Error(), "missing authentication secret") {
		t.Fatalf("missing secret message = %q", err.Error())
	}
}
