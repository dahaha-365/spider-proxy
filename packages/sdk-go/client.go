package spiderproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProxyResponseInit holds constructor inputs for ProxyResponse.
type ProxyResponseInit struct {
	StatusCode     int
	Headers        http.Header
	Body           []byte
	URL            string
	RequestID      string
	GatewayVersion string
	NodeID         string
	ElapsedMs      int64
}

// NewProxyResponse builds a ProxyResponse, canonicalising header keys and
// filling RequestID / GatewayVersion from headers when not supplied.
func NewProxyResponse(init ProxyResponseInit) *ProxyResponse {
	headers := normalizeResponseHeaders(init.Headers)
	body := make([]byte, len(init.Body))
	copy(body, init.Body)
	requestID := init.RequestID
	if requestID == "" {
		requestID = headers.Get("X-SP-Request-Id")
	}
	gatewayVersion := init.GatewayVersion
	if gatewayVersion == "" {
		gatewayVersion = headers.Get("X-SP-Gateway-Version")
	}
	return &ProxyResponse{
		StatusCode:     init.StatusCode,
		Status:         init.StatusCode,
		Headers:        headers,
		Body:           body,
		URL:            init.URL,
		RequestID:      requestID,
		GatewayVersion: gatewayVersion,
		NodeID:         init.NodeID,
		ElapsedMs:      init.ElapsedMs,
	}
}

// OK reports whether the target status is 2xx.
func (r *ProxyResponse) OK() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300
}

// ContentType returns the target Content-Type header, if any.
func (r *ProxyResponse) ContentType() string {
	return r.Headers.Get("Content-Type")
}

// Text decodes the target body as UTF-8 text.
func (r *ProxyResponse) Text() string {
	return string(r.Body)
}

// JSON decodes the target body as JSON into v.
func (r *ProxyResponse) JSON(v any) error {
	return json.Unmarshal(r.Body, v)
}

// Bytes returns the raw target body bytes.
func (r *ProxyResponse) Bytes() []byte {
	return r.Body
}

// Header returns the first value of the named target response header
// (case-insensitive).
func (r *ProxyResponse) Header(name string) string {
	return r.Headers.Get(name)
}

// HeaderValues returns all values of the named target response header.
func (r *ProxyResponse) HeaderValues(name string) []string {
	return r.Headers.Values(name)
}

// GetSetCookie returns every Set-Cookie header value in order.
func (r *ProxyResponse) GetSetCookie() []string {
	return r.Headers.Values("Set-Cookie")
}

func normalizeResponseHeaders(headers http.Header) http.Header {
	out := make(http.Header, len(headers))
	for name, values := range headers {
		key := textproto.CanonicalMIMEHeaderKey(name)
		if key == "" {
			key = name
		}
		for _, value := range values {
			out[key] = append(out[key], value)
		}
	}
	return out
}

// SpiderProxy is a Protocol V1 proxy client with local node scheduling,
// passive health tracking and retry handling. It is safe for concurrent use.
type SpiderProxy struct {
	mu             sync.Mutex
	config         NormalizedConfig
	resolved       *ResolvedConfig
	policies       []Policy
	policyDefaults PolicyDefaults
	registry       *NodeRegistry
	transport      Transport
	clock          func() int64
	rng            func() float64
	sleeper        func(time.Duration)
	logger         Logger
	metrics        MetricsCollector
	secret         string
	keyID          string
	counters       ProxyStats
	closed         bool
}

// NewSpiderProxy constructs a client from opts.
func NewSpiderProxy(opts Options) (*SpiderProxy, error) {
	clock := opts.Clock
	if clock == nil {
		clock = nowMillis
	}
	rng := opts.RNG
	if rng == nil {
		rng = rand.Float64
	}
	logger := opts.Logger
	if logger == nil {
		logger = nopLogger{}
	}

	rawMain, rawNodes, rawPolicies, err := loadRawInputs(opts)
	if err != nil {
		return nil, err
	}
	rawNodes, rawPolicies, err = applyOptionOverrides(rawMain, rawNodes, rawPolicies, opts)
	if err != nil {
		return nil, err
	}
	resolved, err := NormalizeConfig(rawMain, rawNodes, rawPolicies)
	if err != nil {
		return nil, err
	}

	secret := resolveSecret(resolved.Config, opts.Secret, opts.Env)
	if secret == "" {
		return nil, configErrorf("missing authentication secret: set auth.secret, the auth.secretEnv environment variable, or Options.Secret")
	}
	resolved.ResolvedSecret = secret

	transport := opts.Transport
	if transport == nil {
		transport = &HTTPTransport{Client: opts.HTTPClient}
	}

	client := &SpiderProxy{
		config:         resolved.Config,
		resolved:       resolved,
		policies:       resolved.Policies,
		policyDefaults: resolved.PolicyDefaults,
		registry:       NewNodeRegistry(nodeInitsFromNodes(resolved.Nodes), resolved.Config.Scheduler, rng, clock),
		transport:      transport,
		clock:          clock,
		rng:            rng,
		sleeper:        opts.Sleeper,
		logger:         logger,
		metrics:        opts.Metrics,
		secret:         secret,
		keyID:          resolved.Config.Auth.KeyID,
	}
	return client, nil
}

// New is an alias for NewSpiderProxy.
func New(opts Options) (*SpiderProxy, error) {
	return NewSpiderProxy(opts)
}

// SpiderProxyFromFile constructs a client from the YAML config file at path.
func SpiderProxyFromFile(path string, opts Options) (*SpiderProxy, error) {
	opts.ConfigFile = path
	return NewSpiderProxy(opts)
}

// loadRawInputs returns the raw configuration documents for opts before option
// overrides are applied.
func loadRawInputs(opts Options) (map[string]any, any, any, error) {
	switch {
	case opts.ConfigFile != "":
		mainRaw, err := loadYAMLFile(opts.ConfigFile, "config file")
		if err != nil {
			return nil, nil, nil, err
		}
		root, ok := toMapValue(mainRaw)
		if !ok {
			return nil, nil, nil, configErrorf("Configuration must be an object")
		}
		preliminary, err := NormalizeConfig(root, nil, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		baseDir := filepath.Dir(opts.ConfigFile)
		var rawNodes any
		if preliminary.Config.NodesFile != nil && *preliminary.Config.NodesFile != "" {
			nodesPath := *preliminary.Config.NodesFile
			if !filepath.IsAbs(nodesPath) {
				nodesPath = filepath.Join(baseDir, nodesPath)
			}
			rawNodes, err = loadYAMLFile(nodesPath, "nodes file")
			if err != nil {
				return nil, nil, nil, err
			}
		}
		var rawPolicies any
		if preliminary.Config.PoliciesFile != nil && *preliminary.Config.PoliciesFile != "" {
			policiesPath := *preliminary.Config.PoliciesFile
			if !filepath.IsAbs(policiesPath) {
				policiesPath = filepath.Join(baseDir, policiesPath)
			}
			rawPolicies, err = loadYAMLFile(policiesPath, "policies file")
			if err != nil {
				return nil, nil, nil, err
			}
		}
		return root, rawNodes, rawPolicies, nil
	case opts.Config != nil:
		converted, err := toRawAny(opts.Config)
		if err != nil {
			return nil, nil, nil, err
		}
		root, ok := toMapValue(converted)
		if !ok {
			return nil, nil, nil, configErrorf("Configuration must be an object")
		}
		return root, nil, nil, nil
	default:
		return map[string]any{
			"version": 1,
			"client":  map[string]any{},
			"auth":    map[string]any{"keyId": "personal-01"},
		}, nil, nil, nil
	}
}

func ensureObjectField(root map[string]any, key, name string) (map[string]any, error) {
	value, ok := root[key]
	if !ok || value == nil {
		created := map[string]any{}
		root[key] = created
		return created, nil
	}
	object, ok := toMapValue(value)
	if !ok {
		return nil, configErrorf("%s must be an object", name)
	}
	root[key] = object
	return object, nil
}

// applyOptionOverrides merges Options overrides into the raw documents before
// normalization so resolved policy defaults see the effective client settings.
func applyOptionOverrides(root map[string]any, rawNodes, rawPolicies any, opts Options) (any, any, error) {
	if opts.Strategy != "" {
		if !IsStrategy(opts.Strategy) {
			return nil, nil, configErrorf("strategy must be one of: auto, round_robin, random, weighted_random, lowest_latency, highest_success_rate")
		}
		clientMap, err := ensureObjectField(root, "client", "client")
		if err != nil {
			return nil, nil, err
		}
		clientMap["strategy"] = string(opts.Strategy)
	}
	if opts.TimeoutMs != 0 {
		if opts.TimeoutMs < 100 {
			return nil, nil, configErrorf("timeoutMs must be an integer >= 100")
		}
		clientMap, err := ensureObjectField(root, "client", "client")
		if err != nil {
			return nil, nil, err
		}
		clientMap["timeoutMs"] = opts.TimeoutMs
	}
	if opts.MaxRetries != nil {
		if *opts.MaxRetries < 0 {
			return nil, nil, configErrorf("maxRetries must be a non-negative integer")
		}
		clientMap, err := ensureObjectField(root, "client", "client")
		if err != nil {
			return nil, nil, err
		}
		clientMap["maxRetries"] = *opts.MaxRetries
	}
	if opts.Strict != nil {
		clientMap, err := ensureObjectField(root, "client", "client")
		if err != nil {
			return nil, nil, err
		}
		clientMap["strict"] = *opts.Strict
	}
	if opts.KeyID != "" {
		authMap, err := ensureObjectField(root, "auth", "auth")
		if err != nil {
			return nil, nil, err
		}
		authMap["keyId"] = opts.KeyID
	}
	if opts.Secret != "" {
		authMap, err := ensureObjectField(root, "auth", "auth")
		if err != nil {
			return nil, nil, err
		}
		authMap["secret"] = opts.Secret
	}
	if opts.Nodes != nil {
		converted, err := toRawAny(opts.Nodes)
		if err != nil {
			return nil, nil, err
		}
		rawNodes = map[string]any{"version": 1, "nodes": converted}
	}
	if opts.Policies != nil {
		raw, err := policiesConfigToRaw(opts.Policies)
		if err != nil {
			return nil, nil, err
		}
		rawPolicies = raw
	}
	return rawNodes, rawPolicies, nil
}

func nodeInitsFromNodes(nodes []ProxyNode) []NodeInit {
	inits := make([]NodeInit, 0, len(nodes))
	for _, node := range nodes {
		enabled := node.Enabled
		weight := node.Weight
		inits = append(inits, NodeInit{
			ID:       node.ID,
			Region:   node.Region,
			Endpoint: node.Endpoint,
			Enabled:  &enabled,
			Weight:   &weight,
		})
	}
	return inits
}

// Nodes returns the configured nodes in configuration order.
func (c *SpiderProxy) Nodes() []ProxyNode {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registry.Nodes()
}

// Health returns a health snapshot for every node.
func (c *SpiderProxy) Health() []NodeHealth {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registry.Health()
}

// Stats returns a copy of the cumulative client counters.
func (c *SpiderProxy) Stats() ProxyStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counters
}

// Config returns the effective normalised configuration.
func (c *SpiderProxy) Config() NormalizedConfig {
	return c.config
}

// Resolved returns the effective resolved configuration bundle.
func (c *SpiderProxy) Resolved() ResolvedConfig {
	return *c.resolved
}

// Close marks the client closed and releases idle connections of the default
// HTTP transport. It is safe to call more than once.
func (c *SpiderProxy) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	if closer, ok := c.transport.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

// Get performs a GET request through the proxy.
func (c *SpiderProxy) Get(ctx context.Context, rawURL string, opts ...RequestOption) (*ProxyResponse, error) {
	return c.Request(ctx, "GET", rawURL, opts...)
}

// Head performs a HEAD request through the proxy.
func (c *SpiderProxy) Head(ctx context.Context, rawURL string, opts ...RequestOption) (*ProxyResponse, error) {
	return c.Request(ctx, "HEAD", rawURL, opts...)
}

// Delete performs a DELETE request through the proxy.
func (c *SpiderProxy) Delete(ctx context.Context, rawURL string, opts ...RequestOption) (*ProxyResponse, error) {
	return c.Request(ctx, "DELETE", rawURL, opts...)
}

// Post performs a POST request with a raw body. When body is nil a body set
// through RequestOption (for example WithJSON or WithBody) is used instead.
func (c *SpiderProxy) Post(ctx context.Context, rawURL string, body []byte, opts ...RequestOption) (*ProxyResponse, error) {
	ro := buildRequestOptions(opts...)
	if body != nil && !ro.hasBody && !ro.hasJSON {
		ro.Body = body
		ro.hasBody = true
	}
	return c.doRequest(ctx, "POST", rawURL, ro)
}

// Put performs a PUT request with a raw body.
func (c *SpiderProxy) Put(ctx context.Context, rawURL string, body []byte, opts ...RequestOption) (*ProxyResponse, error) {
	ro := buildRequestOptions(opts...)
	if body != nil && !ro.hasBody && !ro.hasJSON {
		ro.Body = body
		ro.hasBody = true
	}
	return c.doRequest(ctx, "PUT", rawURL, ro)
}

// Patch performs a PATCH request with a raw body.
func (c *SpiderProxy) Patch(ctx context.Context, rawURL string, body []byte, opts ...RequestOption) (*ProxyResponse, error) {
	ro := buildRequestOptions(opts...)
	if body != nil && !ro.hasBody && !ro.hasJSON {
		ro.Body = body
		ro.hasBody = true
	}
	return c.doRequest(ctx, "PATCH", rawURL, ro)
}

// Request performs an arbitrary supported HTTP method through the proxy.
func (c *SpiderProxy) Request(ctx context.Context, method, rawURL string, opts ...RequestOption) (*ProxyResponse, error) {
	ro := buildRequestOptions(opts...)
	return c.doRequest(ctx, method, rawURL, ro)
}

func (c *SpiderProxy) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *SpiderProxy) recordMetric(event ProxyMetricEvent) {
	if c.metrics == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	c.metrics.Record(event)
}

func (c *SpiderProxy) doRequest(ctx context.Context, method, rawURL string, ro RequestOptions) (*ProxyResponse, error) {
	if c.isClosed() {
		return nil, clientClosedError()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	startedAt := c.clock()
	resp, attempts, counted, err := c.execute(ctx, method, rawURL, ro)
	methodUpper := upperASCII(method)
	if err != nil {
		if counted {
			c.mu.Lock()
			c.counters.Failures++
			c.mu.Unlock()
			code := ""
			var proxyErr *ProxyError
			if errors.As(err, &proxyErr) {
				code = proxyErr.Code
			}
			c.recordMetric(ProxyMetricEvent{
				Type:       "request",
				Outcome:    "failure",
				Method:     methodUpper,
				ErrorCode:  code,
				Attempts:   attempts,
				DurationMs: c.clock() - startedAt,
			})
		}
		return nil, err
	}
	c.recordMetric(ProxyMetricEvent{
		Type:       "request",
		Outcome:    "success",
		Method:     methodUpper,
		StatusCode: resp.StatusCode,
		NodeID:     resp.NodeID,
		Attempts:   attempts,
		DurationMs: c.clock() - startedAt,
	})
	return resp, nil
}

type targetURLInfo struct {
	url      string
	hostname string
}

func parseTargetURL(rawURL string, query map[string]string) (targetURLInfo, error) {
	if rawURL == "" {
		return targetURLInfo{}, CreateErrorFromCode(CodeInvalidURL, "Target URL must be a non-empty string")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return targetURLInfo{}, CreateErrorFromCode(CodeInvalidURL, "Invalid target URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return targetURLInfo{}, CreateErrorFromCode(CodeInvalidURL, "Target URL must use http or https")
	}
	if parsed.Host == "" {
		return targetURLInfo{}, CreateErrorFromCode(CodeInvalidURL, "Invalid target URL")
	}
	hostname := NormalizeHostname(parsed.Hostname())
	if hostname == "" {
		return targetURLInfo{}, CreateErrorFromCode(CodeInvalidURL, "Invalid target URL")
	}
	if len(query) > 0 {
		values := parsed.Query()
		for key, value := range query {
			values.Set(key, value)
		}
		parsed.RawQuery = values.Encode()
		return targetURLInfo{url: parsed.String(), hostname: hostname}, nil
	}
	return targetURLInfo{url: rawURL, hostname: hostname}, nil
}

type requestBodySpec struct {
	Encoding string `json:"encoding"`
	Data     string `json:"data"`
}

type proxyRequestPayloadOptions struct {
	TimeoutMs        int  `json:"timeoutMs"`
	FollowRedirects  bool `json:"followRedirects"`
	MaxRedirects     int  `json:"maxRedirects"`
	MaxResponseBytes int  `json:"maxResponseBytes"`
}

type proxyRequestPayload struct {
	URL     string                     `json:"url"`
	Method  string                     `json:"method"`
	Headers map[string]string          `json:"headers"`
	Body    *requestBodySpec           `json:"body"`
	Options proxyRequestPayloadOptions `json:"options"`
}

func serializeRequestBody(ro RequestOptions) (*requestBodySpec, error) {
	if ro.hasJSON {
		data, err := marshalJSON(ro.JSON)
		if err != nil {
			return nil, CreateErrorFromCode(CodeInvalidRequest, "Request body could not be serialized as JSON: "+err.Error())
		}
		return &requestBodySpec{Encoding: "base64", Data: base64.StdEncoding.EncodeToString(data)}, nil
	}
	if ro.hasBody && ro.Body != nil {
		return &requestBodySpec{Encoding: "base64", Data: base64.StdEncoding.EncodeToString(ro.Body)}, nil
	}
	return nil, nil
}

func marshalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	data := buf.Bytes()
	if len(data) > 0 && data[len(data)-1] == '\n' {
		data = data[:len(data)-1]
	}
	return data, nil
}

func clampInt(value, fallback, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func (c *SpiderProxy) selectNode(opts SelectOptions) (*NodeRuntime, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registry.Select(opts)
}

func (c *SpiderProxy) recordNodeSuccess(node *NodeRuntime, latencyMs float64, now int64) {
	c.mu.Lock()
	node.RecordSuccess(latencyMs, now)
	c.mu.Unlock()
}

func (c *SpiderProxy) recordNodeFailure(node *NodeRuntime, now int64) {
	c.mu.Lock()
	node.RecordFailure(now)
	c.mu.Unlock()
}

func (c *SpiderProxy) sendAttempt(ctx context.Context, req TransportRequest, remainingMs int64, nodeID string) (*TransportResponse, *ProxyError) {
	attemptCtx, cancel := context.WithTimeout(ctx, time.Duration(remainingMs)*time.Millisecond)
	defer cancel()
	resp, err := c.transport.Do(attemptCtx, req)
	if err == nil {
		if resp == nil {
			return nil, newCodeError(nodeID, CodeGatewayInternalError, "Gateway request failed: empty transport response", nil)
		}
		return resp, nil
	}
	if ctx.Err() != nil {
		return nil, abortedError(ctx.Err())
	}
	if attemptCtx.Err() != nil {
		return nil, newCodeError(nodeID, CodeTargetTimeout, "Request deadline exceeded", attemptCtx.Err())
	}
	var proxyErr *ProxyError
	if errors.As(err, &proxyErr) {
		if proxyErr.NodeID == "" {
			proxyErr.NodeID = nodeID
		}
		return nil, proxyErr
	}
	return nil, newCodeError(nodeID, CodeGatewayInternalError, "Gateway request failed: "+err.Error(), err)
}

func (c *SpiderProxy) sleep(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	if c.sleeper != nil {
		c.sleeper(duration)
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *SpiderProxy) prepareRetry(ctx context.Context, outcome RetryOutcome, method string, attempt, maxAttempts int, idempotent bool, deadline int64) (bool, *ProxyError) {
	deadlineExceeded := c.clock() >= deadline
	if !ShouldRetry(method, outcome, attempt, maxAttempts, idempotent, deadlineExceeded, c.config.Retry) {
		return false, nil
	}
	delayMs := ComputeBackoff(attempt, c.config.Retry, c.rng)
	remaining := deadline - c.clock()
	if remaining <= 0 || int64(delayMs) >= remaining {
		return false, nil
	}
	c.logger.Debug("proxy retry scheduled", "attempt", attempt, "delayMs", delayMs, "outcome", string(outcome.Kind))
	if err := c.sleep(ctx, time.Duration(delayMs)*time.Millisecond); err != nil {
		if ctx.Err() != nil {
			return false, abortedError(ctx.Err())
		}
		return false, abortedError(err)
	}
	return true, nil
}

func (c *SpiderProxy) execute(ctx context.Context, method, rawURL string, ro RequestOptions) (*ProxyResponse, int, bool, error) {
	if c.isClosed() {
		return nil, 0, false, clientClosedError()
	}
	methodUpper := upperASCII(method)
	if !IsSupportedMethod(methodUpper) {
		return nil, 0, false, CreateErrorFromCode(CodeUnsupportedMethod, "Unsupported HTTP method: "+method)
	}
	if ro.hasTimeoutMs && ro.TimeoutMs <= 0 {
		return nil, 0, false, configErrorf("timeoutMs must be a positive number")
	}
	if ro.MaxRetries != nil && *ro.MaxRetries < 0 {
		return nil, 0, false, configErrorf("maxRetries must be a non-negative integer")
	}
	target, err := parseTargetURL(rawURL, ro.Query)
	if err != nil {
		return nil, 0, false, err
	}
	matched := MatchPolicy(c.policies, target.hostname)
	strategy := ro.Strategy
	if strategy == "" && matched != nil {
		strategy = matched.Strategy
	}
	if strategy == "" {
		strategy = c.policyDefaults.Strategy
	}
	if !IsStrategy(strategy) {
		return nil, 0, false, configErrorf("unknown scheduling strategy: %s", string(strategy))
	}
	timeoutMs := c.policyDefaults.TimeoutMs
	if matched != nil {
		timeoutMs = matched.TimeoutMs
	}
	if ro.hasTimeoutMs {
		timeoutMs = ro.TimeoutMs
	}
	if timeoutMs <= 0 {
		return nil, 0, false, configErrorf("timeoutMs must be a positive number")
	}
	maxRetries := c.policyDefaults.MaxRetries
	if matched != nil {
		maxRetries = matched.MaxRetries
	}
	if ro.MaxRetries != nil {
		maxRetries = *ro.MaxRetries
	}
	if maxRetries < 0 {
		return nil, 0, false, configErrorf("maxRetries must be a non-negative integer")
	}
	affinity := c.policyDefaults.Affinity
	if matched != nil {
		affinity = matched.Affinity
	}
	var preferredRegions []string
	if matched != nil {
		preferredRegions = matched.PreferredRegions
	}
	bodySpec, err := serializeRequestBody(ro)
	if err != nil {
		return nil, 0, false, err
	}
	targetHeaders := make(map[string]string, len(ro.Headers))
	for name, value := range ro.Headers {
		targetHeaders[strings.ToLower(name)] = value
	}
	followRedirects := true
	if ro.FollowRedirects != nil {
		followRedirects = *ro.FollowRedirects
	}
	maxRedirects := 5
	if ro.MaxRedirects != nil {
		maxRedirects = clampInt(*ro.MaxRedirects, 5, 0, 5)
	}
	maxResponseBytes := 4194304
	if ro.MaxResponseBytes != nil {
		maxResponseBytes = clampInt(*ro.MaxResponseBytes, 4194304, 1, 4194304)
	}

	startedAt := c.clock()
	deadline := startedAt + int64(timeoutMs)
	maxAttempts := 1 + maxRetries
	if limit := c.config.Retry.MaxAttempts; maxAttempts > limit {
		maxAttempts = limit
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	c.mu.Lock()
	c.counters.Requests++
	c.mu.Unlock()

	attempt := 1
	failedNodeID := ""
	var lastErr *ProxyError
	var lastResponse *ProxyResponse

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, attempt, true, abortedError(ctxErr)
		}
		loopNow := c.clock()
		remaining := deadline - loopNow
		if remaining <= 0 {
			if lastResponse != nil {
				c.mu.Lock()
				c.counters.Successes++
				c.mu.Unlock()
				return lastResponse, attempt, true, nil
			}
			if lastErr != nil {
				return nil, attempt, true, lastErr
			}
			return nil, attempt, true, CreateErrorFromCode(CodeTargetTimeout, "Request deadline exceeded")
		}

		node, selectErr := c.selectNode(SelectOptions{
			Strategy:         strategy,
			Region:           ro.Region,
			PreferredRegions: preferredRegions,
			ExcludeNodeID:    failedNodeID,
			SessionKey:       ro.SessionKey,
			Hostname:         target.hostname,
			PolicyVersion:    1,
			Affinity:         affinity,
			Now:              &loopNow,
		})
		if selectErr != nil {
			return nil, attempt, true, selectErr
		}

		attemptStartedAt := c.clock()
		payload := proxyRequestPayload{
			URL:     target.url,
			Method:  methodUpper,
			Headers: targetHeaders,
			Body:    bodySpec,
			Options: proxyRequestPayloadOptions{
				TimeoutMs:        clampInt(int(remaining), 1000, 1000, 24000),
				FollowRedirects:  followRedirects,
				MaxRedirects:     maxRedirects,
				MaxResponseBytes: maxResponseBytes,
			},
		}
		payloadBytes, marshalErr := marshalJSON(payload)
		if marshalErr != nil {
			return nil, attempt, true, CreateErrorFromCode(CodeInvalidRequest, "Request could not be serialized: "+marshalErr.Error())
		}
		timestamp := strconv.FormatInt(c.clock()/1000, 10)
		nonce := NewNonce()
		authHeaders := BuildAuthHeaders(BuildAuthHeadersInput{
			KeyID:     c.keyID,
			Secret:    c.secret,
			Method:    "POST",
			Path:      ProxyPath,
			Timestamp: timestamp,
			Nonce:     nonce,
			Body:      payloadBytes,
		})
		headers := make(map[string]string, len(authHeaders)+1)
		for name, value := range authHeaders {
			headers[name] = value
		}
		headers["Content-Type"] = "application/json"
		endpoint := strings.TrimRight(node.Endpoint, "/")
		attemptTimeout := remaining
		if attemptTimeout < 1 {
			attemptTimeout = 1
		}
		transportReq := TransportRequest{
			NodeID:    node.ID,
			Endpoint:  endpoint,
			Path:      ProxyPath,
			URL:       endpoint + ProxyPath,
			Method:    "POST",
			Headers:   headers,
			Body:      payloadBytes,
			TimeoutMs: int(attemptTimeout),
		}

		c.mu.Lock()
		c.counters.Attempts++
		c.mu.Unlock()
		c.recordMetric(ProxyMetricEvent{Type: "attempt", NodeID: node.ID, Attempt: attempt, Method: methodUpper})

		rawResp, transportErr := c.sendAttempt(ctx, transportReq, remaining, node.ID)
		if transportErr != nil {
			if transportErr.Code == CodeRequestAborted {
				return nil, attempt, true, transportErr
			}
			c.mu.Lock()
			c.counters.GatewayErrors++
			c.mu.Unlock()
			c.recordNodeFailure(node, c.clock())
			lastErr = transportErr
			c.logger.Debug("proxy transport failure", "nodeId", node.ID, "attempt", attempt, "code", transportErr.Code)
			c.recordMetric(ProxyMetricEvent{
				Type:       "attempt_result",
				NodeID:     node.ID,
				Attempt:    attempt,
				Outcome:    "transport_error",
				ErrorCode:  transportErr.Code,
				DurationMs: c.clock() - attemptStartedAt,
			})
			retry, retryErr := c.prepareRetry(ctx, RetryOutcome{Kind: OutcomeGatewayError, Code: transportErr.Code}, methodUpper, attempt, maxAttempts, ro.Idempotent, deadline)
			if retryErr != nil {
				return nil, attempt, true, retryErr
			}
			if !retry {
				return nil, attempt, true, transportErr
			}
			failedNodeID = node.ID
			attempt++
			c.mu.Lock()
			c.counters.Retries++
			c.mu.Unlock()
			continue
		}

		finishedAt := c.clock()
		responseHeaders := normalizeResponseHeaders(rawResp.Headers)
		errorCodeHeader := responseHeaders.Get("X-SP-Error-Code")
		requestIDHeader := responseHeaders.Get("X-SP-Request-Id")
		gatewayVersion := responseHeaders.Get("X-SP-Gateway-Version")

		if errorCodeHeader != "" {
			gatewayErr := ErrorFromEnvelope(ErrorEnvelopeInput{
				Code:            errorCodeHeader,
				StatusCode:      rawResp.StatusCode,
				Body:            rawResp.Body,
				RequestIDHeader: requestIDHeader,
				NodeID:          node.ID,
			})
			if !IsNonHealthErrorCode(gatewayErr.Code) {
				c.recordNodeFailure(node, finishedAt)
			}
			c.mu.Lock()
			c.counters.GatewayErrors++
			c.mu.Unlock()
			lastErr = gatewayErr
			c.logger.Debug("proxy gateway error", "nodeId", node.ID, "attempt", attempt, "code", gatewayErr.Code, "statusCode", gatewayErr.HTTPStatus)
			c.recordMetric(ProxyMetricEvent{
				Type:       "attempt_result",
				NodeID:     node.ID,
				Attempt:    attempt,
				Outcome:    "gateway_error",
				ErrorCode:  gatewayErr.Code,
				StatusCode: rawResp.StatusCode,
				DurationMs: finishedAt - attemptStartedAt,
			})
			retry, retryErr := c.prepareRetry(ctx, RetryOutcome{Kind: OutcomeGatewayError, Code: gatewayErr.Code}, methodUpper, attempt, maxAttempts, ro.Idempotent, deadline)
			if retryErr != nil {
				return nil, attempt, true, retryErr
			}
			if !retry {
				return nil, attempt, true, gatewayErr
			}
			failedNodeID = node.ID
			attempt++
			c.mu.Lock()
			c.counters.Retries++
			c.mu.Unlock()
			continue
		}

		retryableTarget := containsInt(c.config.Retry.RetryableStatuses, rawResp.StatusCode)
		if retryableTarget {
			c.recordNodeFailure(node, finishedAt)
			c.mu.Lock()
			c.counters.TargetErrors++
			c.mu.Unlock()
		} else {
			latencyMs := finishedAt - attemptStartedAt
			if latencyMs < 0 {
				latencyMs = 0
			}
			c.recordNodeSuccess(node, float64(latencyMs), finishedAt)
		}
		proxyResponse := NewProxyResponse(ProxyResponseInit{
			StatusCode:     rawResp.StatusCode,
			Headers:        responseHeaders,
			Body:           rawResp.Body,
			URL:            target.url,
			RequestID:      requestIDHeader,
			GatewayVersion: gatewayVersion,
			NodeID:         node.ID,
			ElapsedMs:      finishedAt - startedAt,
		})
		lastResponse = proxyResponse
		c.logger.Debug("proxy target response", "nodeId", node.ID, "attempt", attempt, "statusCode", rawResp.StatusCode)
		c.recordMetric(ProxyMetricEvent{
			Type:       "attempt_result",
			NodeID:     node.ID,
			Attempt:    attempt,
			Outcome:    "target_status",
			StatusCode: rawResp.StatusCode,
			DurationMs: finishedAt - attemptStartedAt,
		})

		retry, retryErr := c.prepareRetry(ctx, RetryOutcome{Kind: OutcomeTargetStatus, Status: rawResp.StatusCode}, methodUpper, attempt, maxAttempts, ro.Idempotent, deadline)
		if retryErr != nil {
			return nil, attempt, true, retryErr
		}
		if retry {
			failedNodeID = node.ID
			attempt++
			c.mu.Lock()
			c.counters.Retries++
			c.mu.Unlock()
			continue
		}
		c.mu.Lock()
		c.counters.Successes++
		c.mu.Unlock()
		return proxyResponse, attempt, true, nil
	}
}
