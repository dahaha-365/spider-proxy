package spiderproxy

// Logger receives structured debug information. Implementations must never log
// credentials, cookies or sensitive headers; the SDK only passes non-sensitive
// fields such as node ids, attempt numbers, status codes and error codes.
// A nil Logger is replaced by a no-op logger.
type Logger interface {
	Debug(msg string, fields ...any)
	Info(msg string, fields ...any)
	Warn(msg string, fields ...any)
	Error(msg string, fields ...any)
}

type nopLogger struct{}

func (nopLogger) Debug(string, ...any) {}
func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// ProxyMetricEvent is emitted to a MetricsCollector for attempt and request
// lifecycle events.
type ProxyMetricEvent struct {
	Type       string
	NodeID     string
	Attempt    int
	Method     string
	Outcome    string
	ErrorCode  string
	StatusCode int
	Attempts   int
	DurationMs int64
}

// MetricsCollector receives lifecycle events. Record must not panic; panics are
// recovered by the client and never break request handling.
type MetricsCollector interface {
	Record(event ProxyMetricEvent)
}
