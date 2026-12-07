package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
)

// UpstreamStatus is the result of probing a single upstream.
type UpstreamStatus struct {
	URL     string `json:"url"`
	Healthy bool   `json:"healthy"`
	Error   string `json:"error,omitempty"`
}

// RouteStatus is the readiness of one route's upstream pool.
type RouteStatus struct {
	Name      string           `json:"name"`
	Healthy   bool             `json:"healthy"`
	Upstreams []UpstreamStatus `json:"upstreams"`
}

const defaultHealthTimeout = 2 * time.Second

// Status probes every route's upstream health endpoints concurrently. A route
// is healthy when at least one upstream responds with a 2xx status.
func (g *Gateway) Status(ctx context.Context) []RouteStatus {
	statuses := make([]RouteStatus, len(g.routes))

	var wg sync.WaitGroup
	for i, rt := range g.routes {
		wg.Add(1)
		go func(i int, rt *route) {
			defer wg.Done()
			statuses[i] = rt.status(ctx)
		}(i, rt)
	}
	wg.Wait()

	return statuses
}

func (rt *route) status(ctx context.Context) RouteStatus {
	status := RouteStatus{
		Name:      rt.name,
		Upstreams: make([]UpstreamStatus, len(rt.upstreams)),
	}

	timeout := rt.healthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	client := &http.Client{Timeout: timeout}

	var wg sync.WaitGroup
	for i, upstream := range rt.upstreams {
		wg.Add(1)
		go func(i int, upstream config.UpstreamConfig) {
			defer wg.Done()
			status.Upstreams[i] = probe(ctx, client, upstream.URL, rt.healthPath)
		}(i, upstream)
	}
	wg.Wait()

	for _, upstream := range status.Upstreams {
		if upstream.Healthy {
			status.Healthy = true
			break
		}
	}
	return status
}

func probe(ctx context.Context, client *http.Client, baseURL, healthPath string) UpstreamStatus {
	status := UpstreamStatus{URL: baseURL}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(baseURL, "/")+healthPath, nil)
	if err != nil {
		status.Error = err.Error()
		return status
	}

	resp, err := client.Do(req)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	defer func() { _ = resp.Body.Close() }()

	status.Healthy = resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
	if !status.Healthy {
		status.Error = resp.Status
	}
	return status
}
