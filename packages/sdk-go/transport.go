package spiderproxy

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// TransportRequest is the signed gateway request handed to a Transport.
type TransportRequest struct {
	NodeID    string
	Endpoint  string
	Path      string
	URL       string
	Method    string
	Headers   map[string]string
	Body      []byte
	TimeoutMs int
}

// TransportResponse is the raw gateway response returned by a Transport.
// Headers may use any letter case; the client canonicalises them.
type TransportResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

// Transport sends a signed Protocol V1 request to a gateway node.
type Transport interface {
	Do(ctx context.Context, req TransportRequest) (*TransportResponse, error)
}

// defaultHTTPClient is the clean default HTTP client used by HTTPTransport.
// Its Transport has Proxy set to nil so ambient HTTP_PROXY / HTTPS_PROXY
// environment variables can never redirect gateway traffic; only the target
// URL resolved by the gateway is ever reached.
var defaultHTTPClient = newDefaultHTTPClient()

func newDefaultHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{Transport: transport}
}

// HTTPTransport is the default Transport backed by net/http. A zero-value
// HTTPTransport uses a shared clean client whose Transport.Proxy is nil, so
// ambient proxy environment variables are ignored. Provide a custom
// *http.Client via NewHTTPTransport or Options.HTTPClient to customise TLS or
// connection settings.
type HTTPTransport struct {
	Client *http.Client
}

// NewHTTPTransport returns an HTTPTransport using client. A nil client selects
// the clean default client.
func NewHTTPTransport(client *http.Client) *HTTPTransport {
	return &HTTPTransport{Client: client}
}

func (t *HTTPTransport) httpClient() *http.Client {
	if t.Client != nil {
		return t.Client
	}
	return defaultHTTPClient
}

// Do sends the request with the context deadline derived from TimeoutMs.
func (t *HTTPTransport) Do(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	targetURL := req.URL
	if targetURL == "" {
		targetURL = strings.TrimRight(req.Endpoint, "/") + req.Path
	}
	method := req.Method
	if method == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	for name, value := range req.Headers {
		httpReq.Header.Set(name, value)
	}
	resp, err := t.httpClient().Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &TransportResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header.Clone(),
		Body:       body,
	}, nil
}

// Close releases idle connections held by the transport's HTTP client.
func (t *HTTPTransport) Close() error {
	t.httpClient().CloseIdleConnections()
	return nil
}
