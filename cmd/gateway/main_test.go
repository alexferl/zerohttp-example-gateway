package main

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alexferl/zerohttp/zhtest"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
	"github.com/alexferl/zerohttp-example-gateway/internal/gateway"
)

func newTestGateway(t *testing.T, upstreamURL string) *gateway.Gateway {
	t.Helper()
	gw, err := gateway.New(config.GatewayConfig{
		Routes: []config.RouteConfig{
			{
				Name:      "api",
				Path:      "/api",
				Upstreams: []config.UpstreamConfig{{URL: upstreamURL}},
				HealthCheck: config.HealthCheckConfig{
					Path:    "/health",
					Timeout: 2 * time.Second,
				},
			},
		},
	}, nil)
	zhtest.AssertNoError(t, err)
	t.Cleanup(gw.Close)
	return gw
}

func TestNewAppRoutes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", "yes")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	cfg := config.Default()
	cfg.Gateway.LoadShedding.Enabled = false

	app := newApp(cfg, newTestGateway(t, upstream.URL), nil)
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/livez")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	resp, err = http.Get(ts.URL + "/readyz")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	// Paths not owned by a health endpoint go to the gateway.
	resp, err = http.Get(ts.URL + "/api/users")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	zhtest.AssertEqual(t, "yes", resp.Header.Get("X-Backend"))
	_ = resp.Body.Close()

	// HEAD is served by the GET catch-all.
	req, err := http.NewRequest(http.MethodHead, ts.URL+"/api/users", nil)
	zhtest.AssertNoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()
}

func TestLoadSheddingRejectsWhenSaturated(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	cfg := config.Default()
	cfg.Gateway.LoadShedding = config.LoadSheddingConfig{
		Enabled:      true,
		InitialLimit: 1,
		MinLimit:     1,
		MaxLimit:     1,
	}

	app := newApp(cfg, newTestGateway(t, upstream.URL), nil)
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		resp, err := http.Get(ts.URL + "/api/slow")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first request did not reach the upstream")
	}

	// The single in-flight request saturates the limit, so the next request
	// is shed with 503 before it reaches the gateway.
	resp, err := http.Get(ts.URL + "/api/slow")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()

	close(release)
	<-firstDone
}

func TestReadinessFailsWhenUpstreamDown(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	upstreamURL := upstream.URL
	upstream.Close()

	cfg := config.Default()
	cfg.Gateway.LoadShedding.Enabled = false

	app := newApp(cfg, newTestGateway(t, upstreamURL), nil)
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/readyz")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()
}
