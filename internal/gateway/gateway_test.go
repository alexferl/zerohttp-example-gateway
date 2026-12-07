package gateway

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexferl/zerohttp/zhtest"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
)

func newUpstream(t *testing.T, name string, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("X-Upstream", name)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(name))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func newGateway(t *testing.T, routes ...config.RouteConfig) *Gateway {
	t.Helper()
	g, err := New(config.GatewayConfig{Routes: routes})
	zhtest.AssertNoError(t, err)
	t.Cleanup(g.Close)
	return g
}

func serve(g *Gateway, method, target, host string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if host != "" {
		req.Host = host
	}
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	return rec
}

func TestRoutesByPath(t *testing.T) {
	users, _ := newUpstream(t, "users", http.StatusOK)
	orders, _ := newUpstream(t, "orders", http.StatusOK)

	g := newGateway(t,
		config.RouteConfig{Name: "users", Path: "/users", Upstreams: []string{users.URL}},
		config.RouteConfig{Name: "orders", Path: "/orders", Upstreams: []string{orders.URL}},
	)

	rec := serve(g, http.MethodGet, "/users/123", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	zhtest.AssertEqual(t, "users", rec.Header().Get("X-Upstream"))
	zhtest.AssertEqual(t, "users", rec.Header().Get("X-Gateway-Route"))

	rec = serve(g, http.MethodGet, "/orders/456", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	zhtest.AssertEqual(t, "orders", rec.Header().Get("X-Upstream"))

	rec = serve(g, http.MethodGet, "/other", "")
	zhtest.AssertEqual(t, http.StatusNotFound, rec.Code)
}

func TestPathPrefixDoesNotMatchPartialSegment(t *testing.T) {
	upstream, hits := newUpstream(t, "users", http.StatusOK)
	g := newGateway(t, config.RouteConfig{Name: "users", Path: "/users", Upstreams: []string{upstream.URL}})

	rec := serve(g, http.MethodGet, "/users-admin", "")
	zhtest.AssertEqual(t, http.StatusNotFound, rec.Code)
	zhtest.AssertEqual(t, int32(0), hits.Load())

	rec = serve(g, http.MethodGet, "/users", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	zhtest.AssertEqual(t, int32(1), hits.Load())
}

func TestRoutesByHost(t *testing.T) {
	upstream, _ := newUpstream(t, "api", http.StatusOK)
	g := newGateway(t, config.RouteConfig{
		Name:      "api",
		Host:      "api.example.com",
		Path:      "/",
		Upstreams: []string{upstream.URL},
	})

	rec := serve(g, http.MethodGet, "/anything", "api.example.com:8080")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)

	rec = serve(g, http.MethodGet, "/anything", "other.example.com")
	zhtest.AssertEqual(t, http.StatusNotFound, rec.Code)
}

func TestStripPrefix(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	g := newGateway(t, config.RouteConfig{
		Name:        "api",
		Path:        "/api",
		StripPrefix: "/api",
		Upstreams:   []string{upstream.URL},
	})

	rec := serve(g, http.MethodGet, "/api/users", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	zhtest.AssertEqual(t, "/users", gotPath)
}

func TestLoadBalancesAcrossUpstreams(t *testing.T) {
	first, firstHits := newUpstream(t, "first", http.StatusOK)
	second, secondHits := newUpstream(t, "second", http.StatusOK)

	g := newGateway(t, config.RouteConfig{
		Name:         "users",
		Path:         "/users",
		Upstreams:    []string{first.URL, second.URL},
		LoadBalancer: "round_robin",
	})

	rec := serve(g, http.MethodGet, "/users", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	serve(g, http.MethodGet, "/users", "")

	zhtest.AssertEqual(t, int32(1), firstHits.Load())
	zhtest.AssertEqual(t, int32(1), secondHits.Load())
}

func TestRateLimit(t *testing.T) {
	upstream, _ := newUpstream(t, "users", http.StatusOK)
	g := newGateway(t, config.RouteConfig{
		Name:      "users",
		Path:      "/users",
		Upstreams: []string{upstream.URL},
		RateLimit: config.RateLimitConfig{Enabled: true, Rate: 1, Window: time.Minute},
	})

	rec := serve(g, http.MethodGet, "/users", "")
	zhtest.AssertEqual(t, http.StatusOK, rec.Code)

	rec = serve(g, http.MethodGet, "/users", "")
	zhtest.AssertEqual(t, http.StatusTooManyRequests, rec.Code)
}

func TestCircuitBreaker(t *testing.T) {
	upstream, hits := newUpstream(t, "failing", http.StatusInternalServerError)
	g := newGateway(t, config.RouteConfig{
		Name:      "users",
		Path:      "/users",
		Upstreams: []string{upstream.URL},
		CircuitBreaker: config.CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 1,
			RecoveryTimeout:  time.Hour,
			SuccessThreshold: 1,
		},
	})

	rec := serve(g, http.MethodGet, "/users/1", "")
	zhtest.AssertEqual(t, http.StatusInternalServerError, rec.Code)

	rec = serve(g, http.MethodGet, "/users/1", "")
	zhtest.AssertEqual(t, http.StatusServiceUnavailable, rec.Code)
	zhtest.AssertEqual(t, int32(1), hits.Load())
}

func TestTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(slow.Close)

	g := newGateway(t, config.RouteConfig{
		Name:      "slow",
		Path:      "/slow",
		Upstreams: []string{slow.URL},
		Timeout:   50 * time.Millisecond,
	})

	rec := serve(g, http.MethodGet, "/slow", "")
	zhtest.AssertEqual(t, http.StatusGatewayTimeout, rec.Code)
}

func TestCloseIsIdempotent(t *testing.T) {
	upstream, _ := newUpstream(t, "users", http.StatusOK)
	g := newGateway(t, config.RouteConfig{Name: "users", Path: "/users", Upstreams: []string{upstream.URL}})

	g.Close()
	g.Close()
}
