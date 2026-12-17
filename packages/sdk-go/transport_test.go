package spiderproxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockGateway struct {
	t        *testing.T
	secret   string
	keyID    string
	mu       sync.Mutex
	requests []map[string]any
	raw      []string
	respond  func(w http.ResponseWriter, r *http.Request, payload map[string]any, index int)
}

func newMockGateway(t *testing.T, secret, keyID string, respond func(w http.ResponseWriter, r *http.Request, payload map[string]any, index int)) (*httptest.Server, *mockGateway) {
	t.Helper()
	gateway := &mockGateway{t: t, secret: secret, keyID: keyID, respond: respond}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != ProxyPath {
			t.Errorf("gateway received %s %s, want POST %s", r.Method, r.URL.Path, ProxyPath)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		headers := r.Header
		if headers.Get("X-SP-Version") != "1" {
			t.Errorf("X-SP-Version = %q", headers.Get("X-SP-Version"))
		}
		if headers.Get("X-SP-Key-Id") != keyID {
			t.Errorf("X-SP-Key-Id = %q, want %q", headers.Get("X-SP-Key-Id"), keyID)
		}
		if headers.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q", headers.Get("Content-Type"))
		}
		timestamp := headers.Get("X-SP-Timestamp")
		ts, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil {
			t.Errorf("X-SP-Timestamp %q is not an integer", timestamp)
		} else if now := time.Now().Unix(); ts < now-60 || ts > now+60 {
			t.Errorf("X-SP-Timestamp %d outside window around %d", ts, now)
		}
		nonce := headers.Get("X-SP-Nonce")
		if !noncePattern.MatchString(nonce) {
			t.Errorf("X-SP-Nonce %q invalid", nonce)
		}
		sha := headers.Get("X-SP-Content-SHA256")
		if sha != ComputeContentSHA256(body) {
			t.Errorf("X-SP-Content-SHA256 mismatch")
		}
		canonical := CanonicalRequest("POST", ProxyPath, timestamp, nonce, sha)
		if !VerifySignature(secret, canonical, headers.Get("X-SP-Signature")) {
			t.Errorf("X-SP-Signature does not verify")
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("payload is not JSON: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		gateway.mu.Lock()
		index := len(gateway.requests)
		gateway.requests = append(gateway.requests, payload)
		gateway.raw = append(gateway.raw, string(body))
		gateway.mu.Unlock()
		gateway.respond(w, r, payload, index)
	}))
	t.Cleanup(server.Close)
	return server, gateway
}

func (g *mockGateway) snapshot() []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]map[string]any, len(g.requests))
	copy(out, g.requests)
	return out
}

func (g *mockGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func TestHTTPTransportSignedRoundTrip(t *testing.T) {
	server, gateway := newMockGateway(t, "transport-secret", "transport-key", func(w http.ResponseWriter, r *http.Request, payload map[string]any, index int) {
		headers := w.Header()
		headers.Set("Content-Type", "application/json")
		headers.Add("Set-Cookie", "a=1; Path=/")
		headers.Add("Set-Cookie", "b=2; HttpOnly")
		headers.Set("X-SP-Request-Id", "req_http_1")
		headers.Set("X-SP-Gateway-Version", "1.0.0")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	nodes := []ProxyNode{{ID: "local", Endpoint: server.URL + "/", Enabled: true, Weight: 100}}
	client := newTestClient(t, nil, nodes, nil, func(o *Options) {
		o.Secret = "transport-secret"
		o.KeyID = "transport-key"
		o.Clock = nil // use the real wall clock for the signed timestamp
	})

	resp, err := client.Get(context.Background(), "https://target.example/page?x=1")
	if err != nil {
		t.Fatalf("Get via default HTTP transport: %v", err)
	}
	if resp.StatusCode != 201 || resp.Status != 201 || !resp.OK() {
		t.Fatalf("status = %d, ok=%v", resp.StatusCode, resp.OK())
	}
	var decoded map[string]any
	if err := resp.JSON(&decoded); err != nil || decoded["ok"] != true {
		t.Fatalf("JSON decode = %v, %v", decoded, err)
	}
	if resp.Text() != `{"ok":true}` {
		t.Fatalf("Text() = %q", resp.Text())
	}
	if cookies := resp.GetSetCookie(); len(cookies) != 2 || cookies[0] != "a=1; Path=/" || cookies[1] != "b=2; HttpOnly" {
		t.Fatalf("multi Set-Cookie not preserved: %v", cookies)
	}
	if resp.RequestID != "req_http_1" || resp.GatewayVersion != "1.0.0" || resp.NodeID != "local" {
		t.Fatalf("response metadata = %+v", resp)
	}
	if resp.URL != "https://target.example/page?x=1" {
		t.Fatalf("response URL = %q", resp.URL)
	}
	if resp.ContentType() != "application/json" {
		t.Fatalf("content type = %q", resp.ContentType())
	}
	if resp.ElapsedMs < 0 {
		t.Fatalf("elapsedMs = %d", resp.ElapsedMs)
	}

	payloads := gateway.snapshot()
	if len(payloads) != 1 {
		t.Fatalf("gateway requests = %d, want 1", len(payloads))
	}
	payload := payloads[0]
	if payload["url"] != "https://target.example/page?x=1" || payload["method"] != "GET" {
		t.Fatalf("payload = %v", payload)
	}
	if body := payloadBodyBytes(t, payload); body != nil {
		t.Fatalf("GET body = %v, want null", body)
	}
	if headers := payloadHeadersMap(t, payload); len(headers) != 0 {
		t.Fatalf("GET headers = %v, want {}", headers)
	}
	if timeout := asInt(t, payloadOptionsMap(t, payload)["timeoutMs"]); timeout != 24000 {
		t.Fatalf("payload timeoutMs = %d, want 24000", timeout)
	}

	// POST with JSON body travels through the real transport as base64 JSON.
	if _, err := client.Post(context.Background(), "https://target.example/submit", nil, WithJSON(map[string]string{"a": "b"})); err != nil {
		t.Fatalf("Post via default HTTP transport: %v", err)
	}
	payloads = gateway.snapshot()
	if len(payloads) != 2 {
		t.Fatalf("gateway requests = %d, want 2", len(payloads))
	}
	if payloads[1]["method"] != "POST" || payloads[1]["url"] != "https://target.example/submit" {
		t.Fatalf("POST payload = %v", payloads[1])
	}
	if body := payloadBodyBytes(t, payloads[1]); string(body) != `{"a":"b"}` {
		t.Fatalf("POST body = %q", body)
	}
	stats := client.Stats()
	if stats.Requests != 2 || stats.Successes != 2 || stats.Attempts != 2 || stats.Retries != 0 || stats.GatewayErrors != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestHTTPTransportGatewayErrorRetryAndPassThrough(t *testing.T) {
	var flakyMu sync.Mutex
	flakyCalls := 0
	server, gateway := newMockGateway(t, "transport-secret", "transport-key", func(w http.ResponseWriter, r *http.Request, payload map[string]any, index int) {
		target, _ := payload["url"].(string)
		switch target {
		case "https://flaky.example/":
			// First attempt: gateway error envelope (retryable); second: target success.
			flakyMu.Lock()
			flakyCalls++
			call := flakyCalls
			flakyMu.Unlock()
			if call == 1 {
				w.Header().Set("X-SP-Error-Code", CodeGatewayInternalError)
				w.Header().Set("X-SP-Request-Id", "req_flaky")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":"GATEWAY_INTERNAL_ERROR","message":"temporary failure","requestId":"req_flaky","retryable":true}}`))
				return
			}
			w.Header().Set("X-SP-Request-Id", "req_flaky_ok")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("recovered"))
		case "https://blocked.example/":
			w.Header().Set("X-SP-Error-Code", CodeSSRFBlocked)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"SSRF_BLOCKED","message":"blocked by policy","requestId":"req_ssrf","retryable":false}}`))
		case "https://missing.example/":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("target not found"))
		default:
			// A gateway 502 without X-SP-Error-Code is treated as a target response per the wire contract.
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<html>bad gateway</html>"))
		}
	})
	nodes := []ProxyNode{{ID: "local", Endpoint: server.URL, Enabled: true, Weight: 100}}
	client := newTestClient(t, nil, nodes, map[string]any{
		"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 3},
	}, func(o *Options) {
		o.Secret = "transport-secret"
		o.KeyID = "transport-key"
		o.Clock = nil
	})

	// 1. Retryable gateway error over real HTTP: retried and recovered.
	resp, err := client.Get(context.Background(), "https://flaky.example/")
	if err != nil {
		t.Fatalf("flaky Get: %v", err)
	}
	if resp.StatusCode != 200 || resp.Text() != "recovered" || resp.NodeID != "local" {
		t.Fatalf("flaky resp = %+v", resp)
	}
	if gateway.count() != 2 {
		t.Fatalf("flaky gateway attempts = %d, want 2", gateway.count())
	}
	stats := client.Stats()
	if stats.Retries != 1 || stats.GatewayErrors != 1 || stats.Attempts != 2 || stats.Successes != 1 {
		t.Fatalf("stats after flaky = %+v", stats)
	}

	// 2. Non-retryable gateway error with envelope is mapped to a typed error.
	before := gateway.count()
	_, err = client.Get(context.Background(), "https://blocked.example/")
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) {
		t.Fatalf("blocked err = %v", err)
	}
	if proxyErr.Code != CodeSSRFBlocked || proxyErr.Exception != ExceptionSecurity || proxyErr.HTTPStatus != 403 || proxyErr.Retryable {
		t.Fatalf("blocked error = %+v", proxyErr)
	}
	if proxyErr.RequestID != "req_ssrf" || proxyErr.Message != "blocked by policy" || proxyErr.NodeID != "local" {
		t.Fatalf("blocked error metadata = %+v", proxyErr)
	}
	if !errors.Is(err, ErrSecurity) {
		t.Fatal("blocked error must map to ErrSecurity")
	}
	if gateway.count() != before+1 {
		t.Fatalf("blocked gateway attempts = %d, want 1 (no retry)", gateway.count()-before)
	}

	// 3. Target 404 without error header is a normal response (not an error).
	resp, err = client.Get(context.Background(), "https://missing.example/")
	if err != nil {
		t.Fatalf("missing Get: %v", err)
	}
	if resp.StatusCode != 404 || resp.Text() != "target not found" || resp.OK() {
		t.Fatalf("missing resp = %+v", resp)
	}

	// 4. Response without X-SP-Error-Code is always a target response.
	resp, err = client.Get(context.Background(), "https://no-header.example/")
	if err != nil {
		t.Fatalf("no-header Get: %v", err)
	}
	if resp.StatusCode != 502 || resp.Text() != "<html>bad gateway</html>" {
		t.Fatalf("no-header resp = %+v", resp)
	}
	// 1 (blocked) + 1 (missing 404) + 3 (502 is a retryable target status for GET).
	if gateway.count() != before+5 {
		t.Fatalf("gateway requests = %d, want %d", gateway.count(), before+5)
	}
	if stats := client.Stats(); stats.TargetErrors != 3 {
		t.Fatalf("targetErrors = %d, want 3 (502 retried three times, 404 is a success)", stats.TargetErrors)
	}
}

func TestHTTPTransportPerAttemptTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	nodes := []ProxyNode{{ID: "local", Endpoint: slow.URL, Enabled: true, Weight: 100}}
	client := newTestClient(t, nil, nodes, map[string]any{
		"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
	}, func(o *Options) {
		o.Secret = "test-secret"
		o.KeyID = "test-key"
		o.Clock = nil
		o.TimeoutMs = 120
	})
	start := time.Now()
	_, err := client.Get(context.Background(), "https://slow.example/")
	elapsed := time.Since(start)
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) {
		t.Fatalf("timeout err = %v", err)
	}
	if proxyErr.Code != CodeTargetTimeout || proxyErr.Exception != ExceptionUpstream || proxyErr.HTTPStatus != 504 || !proxyErr.Retryable {
		t.Fatalf("timeout error = %+v", proxyErr)
	}
	if !errors.Is(err, ErrUpstream) {
		t.Fatal("timeout must map to ErrUpstream")
	}
	if proxyErr.NodeID != "local" {
		t.Fatalf("timeout nodeId = %q", proxyErr.NodeID)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}

	// Direct transport call with a shorter request timeout also fails promptly.
	transport := NewHTTPTransport(nil)
	start = time.Now()
	_, err = transport.Do(context.Background(), TransportRequest{
		URL:       slow.URL + ProxyPath,
		Method:    http.MethodPost,
		Headers:   map[string]string{"Content-Type": "application/json"},
		Body:      []byte("{}"),
		TimeoutMs: 60,
	})
	if err == nil {
		t.Fatal("direct transport timeout returned nil error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("direct transport timeout err = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("direct transport timeout took too long: %v", elapsed)
	}
}

func TestHTTPTransportDirectDo(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ProxyPath || r.Method != http.MethodPost {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Test") != "1" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "missing header", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Echo", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("echo:" + string(body)))
	}))
	t.Cleanup(echo.Close)

	transport := NewHTTPTransport(nil)
	resp, err := transport.Do(context.Background(), TransportRequest{
		URL:       echo.URL + ProxyPath,
		Method:    http.MethodPost,
		Headers:   map[string]string{"X-Test": "1", "Content-Type": "application/json"},
		Body:      []byte(`{"a":1}`),
		TimeoutMs: 2000,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != 201 || resp.Headers.Get("X-Echo") != "yes" || string(resp.Body) != `echo:{"a":1}` {
		t.Fatalf("resp = %+v", resp)
	}

	// Zero-value HTTPTransport works and builds the URL from Endpoint + Path.
	var zero HTTPTransport
	resp, err = zero.Do(context.Background(), TransportRequest{
		Endpoint:  echo.URL + "/",
		Path:      ProxyPath,
		Method:    http.MethodPost,
		Headers:   map[string]string{"X-Test": "1", "Content-Type": "application/json"},
		Body:      []byte("hello"),
		TimeoutMs: 2000,
	})
	if err != nil {
		t.Fatalf("zero value Do: %v", err)
	}
	if resp.StatusCode != 201 || string(resp.Body) != "echo:hello" {
		t.Fatalf("zero value resp = %+v", resp)
	}

	// Cancelled context errors immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := zero.Do(ctx, TransportRequest{URL: echo.URL + ProxyPath, Method: http.MethodPost, Body: []byte("{}")}); err == nil {
		t.Fatal("cancelled context Do returned nil error")
	}
	if err := zero.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDefaultHTTPTransportIgnoresProxyEnv(t *testing.T) {
	base, ok := defaultHTTPClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("default client transport type = %T", defaultHTTPClient.Transport)
	}
	if base.Proxy != nil {
		t.Fatal("default transport must have Proxy=nil so ambient HTTP_PROXY cannot redirect gateway traffic")
	}
	if NewHTTPTransport(nil).httpClient() != defaultHTTPClient {
		t.Fatal("NewHTTPTransport(nil) must use the clean default client")
	}
	custom := &http.Client{}
	if NewHTTPTransport(custom).httpClient() != custom {
		t.Fatal("NewHTTPTransport(custom) must use the provided client")
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	server, gateway := newMockGateway(t, "transport-secret", "transport-key", func(w http.ResponseWriter, r *http.Request, payload map[string]any, index int) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxy env ignored"))
	})
	nodes := []ProxyNode{{ID: "local", Endpoint: server.URL, Enabled: true, Weight: 100}}
	client := newTestClient(t, nil, nodes, nil, func(o *Options) {
		o.Secret = "transport-secret"
		o.KeyID = "transport-key"
		o.Clock = nil
	})
	resp, err := client.Get(context.Background(), "https://example.com/")
	if err != nil {
		t.Fatalf("Get with HTTP_PROXY set: %v", err)
	}
	if resp.Text() != "proxy env ignored" || gateway.count() != 1 {
		t.Fatalf("resp = %+v gateway=%d", resp, gateway.count())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestClientUsesProvidedHTTPClient(t *testing.T) {
	var mu sync.Mutex
	var seen []*http.Request
	var bodies [][]byte
	custom := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		seen = append(seen, req.Clone(context.Background()))
		bodies = append(bodies, body)
		mu.Unlock()
		headers := http.Header{
			"Content-Type":         {"text/plain"},
			"X-SP-Request-Id":      {"req_custom"},
			"X-SP-Gateway-Version": {"9.9.9"},
		}
		return &http.Response{
			StatusCode: 200,
			Header:     headers,
			Body:       io.NopCloser(strings.NewReader("from custom client")),
			Request:    req,
		}, nil
	})}
	nodes := []ProxyNode{{ID: "node", Endpoint: "https://node.gateway.test", Enabled: true, Weight: 100}}
	client := newTestClient(t, nil, nodes, nil, func(o *Options) {
		o.HTTPClient = custom
	})
	resp, err := client.Get(context.Background(), "https://example.com/resource")
	if err != nil {
		t.Fatalf("Get with custom HTTPClient: %v", err)
	}
	if resp.Text() != "from custom client" || resp.RequestID != "req_custom" || resp.GatewayVersion != "9.9.9" || resp.NodeID != "node" {
		t.Fatalf("resp = %+v", resp)
	}
	mu.Lock()
	if len(seen) != 1 {
		t.Fatalf("custom HTTPClient calls = %d, want 1", len(seen))
	}
	req := seen[0]
	body := bodies[0]
	mu.Unlock()
	if req.Method != http.MethodPost || req.URL.String() != "https://node.gateway.test/v1/proxy" {
		t.Fatalf("request = %s %s", req.Method, req.URL)
	}
	headers := map[string]string{}
	for _, name := range []string{"X-SP-Version", "X-SP-Key-Id", "X-SP-Timestamp", "X-SP-Nonce", "X-SP-Content-SHA256", "X-SP-Signature", "Content-Type"} {
		headers[name] = req.Header.Get(name)
	}
	if headers["X-SP-Version"] != "1" || headers["X-SP-Key-Id"] != "test-key" || headers["Content-Type"] != "application/json" {
		t.Fatalf("signed headers = %v", headers)
	}
	canonical := CanonicalRequest("POST", ProxyPath, headers["X-SP-Timestamp"], headers["X-SP-Nonce"], headers["X-SP-Content-SHA256"])
	if !VerifySignature("test-secret", canonical, headers["X-SP-Signature"]) {
		t.Fatal("custom HTTPClient request signature does not verify")
	}
	if headers["X-SP-Content-SHA256"] != ComputeContentSHA256(body) {
		t.Fatal("signed content hash does not match body sent through custom client")
	}

	// A RoundTripper error maps to GatewayError with the cause preserved.
	cause := errors.New("round trip exploded")
	failing := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, cause
	})}
	clientFail := newTestClient(t, nil, nodes, map[string]any{
		"retry": map[string]any{"jitter": false, "backoffBaseMs": 0, "backoffMaxMs": 0, "maxAttempts": 1},
	}, func(o *Options) {
		o.HTTPClient = failing
	})
	_, err = clientFail.Get(context.Background(), "https://example.com/")
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) || proxyErr.Code != CodeGatewayInternalError || !errors.Is(err, ErrGateway) {
		t.Fatalf("roundtripper error = %+v", proxyErr)
	}
	if !errors.Is(err, cause) {
		t.Fatal("transport cause not preserved")
	}

	// Explicit Transport takes precedence over HTTPClient.
	scripted := &scriptedTransport{}
	clientScripted := newTestClient(t, scripted, nodes, nil, func(o *Options) {
		o.HTTPClient = failing
	})
	if _, err := clientScripted.Get(context.Background(), "https://example.com/"); err != nil {
		t.Fatalf("scripted transport with HTTPClient set: %v", err)
	}
	if scripted.RequestCount() != 1 {
		t.Fatalf("scripted transport calls = %d, want 1", scripted.RequestCount())
	}
}

func TestHTTPTransportClose(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	transport := NewHTTPTransport(nil)
	req := TransportRequest{URL: server.URL + ProxyPath, Method: http.MethodPost, Headers: map[string]string{"Content-Type": "application/json"}, Body: []byte("{}"), TimeoutMs: 2000}
	if _, err := transport.Do(context.Background(), req); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if err := transport.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := transport.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	// Closing idle connections must not prevent later requests.
	if _, err := transport.Do(context.Background(), req); err != nil {
		t.Fatalf("Do after Close: %v", err)
	}
	if calls != 2 {
		t.Fatalf("server requests = %d, want 2", calls)
	}
}
