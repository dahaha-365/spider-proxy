package spiderproxy

import (
	"net/http"
	"time"
)

// Options configures a SpiderProxy client.
//
// Configuration can come from ConfigFile (a YAML config file plus its nodes
// and policies files), from an inline Config document (a map matching the
// configuration schema) or from the inline Nodes/Policies/client fields. The
// fields Strategy, TimeoutMs, MaxRetries, Strict, KeyID and Secret override
// the loaded configuration.
//
// Nodes supplied inline are used as given: construct them with NewProxyNode
// (enabled=true, weight=100) or set every field explicitly.
type Options struct {
	ConfigFile string
	Config     any
	Nodes      []ProxyNode
	Policies   *PoliciesConfig

	Strategy   Strategy
	TimeoutMs  int
	MaxRetries *int
	Strict     *bool

	Secret string
	KeyID  string

	Logger    Logger
	Transport Transport
	Metrics   MetricsCollector
	// HTTPClient configures the default HTTPTransport when Transport is nil.
	HTTPClient *http.Client

	// Clock returns Unix milliseconds. Defaults to time.Now().UnixMilli().
	Clock func() int64
	// RNG returns a float in [0, 1). Defaults to math/rand.Float64.
	RNG func() float64
	// Sleeper performs retry backoff sleeps. Defaults to a context-aware timer.
	Sleeper func(time.Duration)
	// Env overrides the process environment for auth.secretEnv lookup.
	Env map[string]string
}

// RequestOptions holds per-request overrides. Prefer the RequestOption helpers.
type RequestOptions struct {
	Region           string
	Strategy         Strategy
	SessionKey       string
	TimeoutMs        int
	MaxRetries       *int
	Idempotent       bool
	Headers          map[string]string
	Body             []byte
	JSON             any
	Query            map[string]string
	FollowRedirects  *bool
	MaxRedirects     *int
	MaxResponseBytes *int

	hasBody      bool
	hasJSON      bool
	hasTimeoutMs bool
}

// RequestOption mutates RequestOptions for one request.
type RequestOption func(*RequestOptions)

// WithRegion restricts node selection to nodes in region.
func WithRegion(region string) RequestOption {
	return func(o *RequestOptions) { o.Region = region }
}

// WithStrategy overrides the scheduling strategy for the request.
func WithStrategy(strategy Strategy) RequestOption {
	return func(o *RequestOptions) { o.Strategy = strategy }
}

// WithSessionKey sets the session affinity key for the request.
func WithSessionKey(key string) RequestOption {
	return func(o *RequestOptions) { o.SessionKey = key }
}

// WithTimeout sets the total request deadline (shared by all attempts).
func WithTimeout(timeout time.Duration) RequestOption {
	return func(o *RequestOptions) {
		o.TimeoutMs = int(timeout / time.Millisecond)
		o.hasTimeoutMs = true
	}
}

// WithTimeoutMs sets the total request deadline in milliseconds (shared by all
// attempts; the protocol payload timeout is clamped to 1000..24000 per attempt).
func WithTimeoutMs(ms int) RequestOption {
	return func(o *RequestOptions) {
		o.TimeoutMs = ms
		o.hasTimeoutMs = true
	}
}

// WithMaxRetries overrides the effective maxRetries for the request.
func WithMaxRetries(maxRetries int) RequestOption {
	return func(o *RequestOptions) {
		value := maxRetries
		o.MaxRetries = &value
	}
}

// WithIdempotent marks the request as safe to replay regardless of method.
func WithIdempotent(idempotent bool) RequestOption {
	return func(o *RequestOptions) { o.Idempotent = idempotent }
}

// WithHeaders adds or replaces target request headers. Header names are
// lowercased in the gateway payload.
func WithHeaders(headers map[string]string) RequestOption {
	return func(o *RequestOptions) {
		if o.Headers == nil {
			o.Headers = make(map[string]string, len(headers))
		}
		for name, value := range headers {
			o.Headers[name] = value
		}
	}
}

// WithHeader sets one target request header.
func WithHeader(name, value string) RequestOption {
	return func(o *RequestOptions) {
		if o.Headers == nil {
			o.Headers = map[string]string{}
		}
		o.Headers[name] = value
	}
}

// WithBody sets a raw target request body.
func WithBody(body []byte) RequestOption {
	return func(o *RequestOptions) {
		o.Body = body
		o.hasBody = true
		o.hasJSON = false
	}
}

// WithJSON serialises value as JSON and sets it as the target request body.
func WithJSON(value any) RequestOption {
	return func(o *RequestOptions) {
		o.JSON = value
		o.hasJSON = true
		o.hasBody = false
	}
}

// WithQuery adds or replaces target URL query parameters.
func WithQuery(query map[string]string) RequestOption {
	return func(o *RequestOptions) {
		if o.Query == nil {
			o.Query = make(map[string]string, len(query))
		}
		for key, value := range query {
			o.Query[key] = value
		}
	}
}

// WithFollowRedirects controls whether the gateway follows target redirects.
func WithFollowRedirects(follow bool) RequestOption {
	return func(o *RequestOptions) {
		value := follow
		o.FollowRedirects = &value
	}
}

// WithMaxRedirects sets the maximum number of target redirects (clamped 0..5).
func WithMaxRedirects(maxRedirects int) RequestOption {
	return func(o *RequestOptions) {
		value := maxRedirects
		o.MaxRedirects = &value
	}
}

// WithMaxResponseBytes sets the maximum target response size in bytes (clamped
// 1..4194304).
func WithMaxResponseBytes(maxBytes int) RequestOption {
	return func(o *RequestOptions) {
		value := maxBytes
		o.MaxResponseBytes = &value
	}
}

func buildRequestOptions(options ...RequestOption) RequestOptions {
	var out RequestOptions
	for _, option := range options {
		if option != nil {
			option(&out)
		}
	}
	return out
}
