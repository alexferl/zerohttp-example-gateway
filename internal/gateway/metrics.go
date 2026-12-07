package gateway

import (
	"net/http"
	"time"

	"github.com/alexferl/zerohttp/metrics"
)

var upstreamLatencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// metricsTransport records upstream request counts and latency per route. The
// reverse proxy preserves the incoming request context, so the metrics
// registry installed by zerohttp's middleware is available here.
type metricsTransport struct {
	next  http.RoundTripper
	route string
}

func newMetricsTransport(next http.RoundTripper, route string) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return &metricsTransport{next: next, route: route}
}

func (t *metricsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.next.RoundTrip(req)
	elapsed := time.Since(start).Seconds()

	registry := metrics.SafeRegistry(metrics.GetRegistry(req.Context()))
	upstream := req.URL.Host

	registry.Histogram("gateway_upstream_duration_seconds", upstreamLatencyBuckets, "route", "upstream").
		WithLabelValues(t.route, upstream).
		Observe(elapsed)

	result := "error"
	if err == nil {
		result = statusClass(resp.StatusCode)
	}
	registry.Counter("gateway_upstream_requests_total", "route", "upstream", "result").
		WithLabelValues(t.route, upstream, result).
		Inc()

	return resp, err
}

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}
