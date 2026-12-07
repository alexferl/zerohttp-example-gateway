package gateway

import (
	"net"
	"net/http"
	"strings"

	zh "github.com/alexferl/zerohttp"
	"github.com/alexferl/zerohttp/metrics"
	"github.com/alexferl/zerohttp/middleware/circuitbreaker"
	"github.com/alexferl/zerohttp/middleware/ratelimit"
	"github.com/alexferl/zerohttp/middleware/reverseproxy"
	"github.com/alexferl/zerohttp/middleware/timeout"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
)

// Gateway dispatches requests to the first matching route.
type Gateway struct {
	routes []*route
}

type route struct {
	name    string
	host    string
	path    string
	handler http.Handler
	cleanup func()
}

// New builds the route table from configuration. Each route gets its own
// reverse proxy and policy chain, and the first matching route wins.
func New(cfg config.GatewayConfig) (*Gateway, error) {
	g := &Gateway{routes: make([]*route, 0, len(cfg.Routes))}

	for _, rc := range cfg.Routes {
		proxy, cleanup := reverseproxy.New(proxyConfig(rc))

		handler := proxy(proxyFallback)
		if rc.Timeout > 0 {
			handler = timeout.New(timeout.Config{
				Duration:   rc.Timeout,
				StatusCode: http.StatusGatewayTimeout,
			})(handler)
		}
		if rc.CircuitBreaker.Enabled {
			handler = circuitbreaker.New(circuitbreaker.Config{
				FailureThreshold: rc.CircuitBreaker.FailureThreshold,
				RecoveryTimeout:  rc.CircuitBreaker.RecoveryTimeout,
				SuccessThreshold: rc.CircuitBreaker.SuccessThreshold,
			})(handler)
		}
		if rc.RateLimit.Enabled {
			handler = ratelimit.New(ratelimit.Config{
				Rate:   rc.RateLimit.Rate,
				Window: rc.RateLimit.Window,
			})(handler)
		}

		g.routes = append(g.routes, &route{
			name:    rc.Name,
			host:    rc.Host,
			path:    rc.Path,
			handler: handler,
			cleanup: cleanup,
		})
	}

	return g, nil
}

// proxyFallback runs if the proxy middleware does not handle the request.
var proxyFallback = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_ = zh.NewProblemDetail(http.StatusBadGateway, "no upstream handled the request").Render(w)
})

// ServeHTTP implements http.Handler and is mounted as the router's catch-all.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, rt := range g.routes {
		if !rt.matches(r) {
			continue
		}
		w.Header().Set("X-Gateway-Route", rt.name)
		metrics.SafeRegistry(metrics.GetRegistry(r.Context())).
			Counter("gateway_requests_total", "route").
			WithLabelValues(rt.name).
			Inc()
		rt.handler.ServeHTTP(w, r)
		return
	}

	_ = zh.NewProblemDetail(http.StatusNotFound, "no route matched").Render(w)
}

// Close releases resources held by the route proxies.
func (g *Gateway) Close() {
	for _, rt := range g.routes {
		if rt.cleanup != nil {
			rt.cleanup()
		}
	}
}

func (rt *route) matches(r *http.Request) bool {
	if rt.host != "" && !hostMatches(rt.host, r.Host) {
		return false
	}
	return pathMatches(rt.path, r.URL.Path)
}

// pathMatches treats the configured path as a prefix on segment boundaries, so
// "/users" matches "/users" and "/users/123" but not "/users-admin". A trailing
// "/*" is accepted and stripped.
func pathMatches(pattern, path string) bool {
	prefix := strings.TrimSuffix(pattern, "/*")
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// hostMatches compares the configured host with the request host, ignoring the
// port on the request side.
func hostMatches(configured, request string) bool {
	if strings.EqualFold(configured, request) {
		return true
	}
	if host, _, err := net.SplitHostPort(request); err == nil {
		return strings.EqualFold(configured, host)
	}
	return false
}

func proxyConfig(rc config.RouteConfig) reverseproxy.Config {
	cfg := reverseproxy.Config{
		LoadBalancer:        loadBalancer(rc.LoadBalancer),
		HealthCheckInterval: rc.HealthCheck.Interval,
		HealthCheckTimeout:  rc.HealthCheck.Timeout,
		HealthCheckPath:     rc.HealthCheck.Path,
		StripPrefix:         rc.StripPrefix,
	}

	if len(rc.Upstreams) == 1 {
		cfg.Target = rc.Upstreams[0]
		return cfg
	}

	cfg.Targets = make([]reverseproxy.Backend, 0, len(rc.Upstreams))
	for _, upstream := range rc.Upstreams {
		cfg.Targets = append(cfg.Targets, reverseproxy.Backend{
			Target:  upstream,
			Weight:  1,
			Healthy: new(true),
		})
	}
	return cfg
}

func loadBalancer(name string) reverseproxy.LoadBalancerAlgorithm {
	switch name {
	case "random":
		return reverseproxy.Random
	case "least_connections":
		return reverseproxy.LeastConnections
	default:
		return reverseproxy.RoundRobin
	}
}
