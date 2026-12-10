package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	zh "github.com/alexferl/zerohttp"
	zctracer "github.com/alexferl/zerohttp-contrib/middleware/tracer/otel"
	"github.com/alexferl/zerohttp/healthcheck"
	"github.com/alexferl/zerohttp/metrics"
	"github.com/alexferl/zerohttp/middleware/loadshed"
	"github.com/alexferl/zerohttp/middleware/tracer"
	"github.com/alexferl/zerohttp/trace"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
	"github.com/alexferl/zerohttp-example-gateway/internal/gateway"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		if errors.Is(err, config.ErrHelp) {
			return
		}
		log.Fatalf("config: %v", err)
	}

	if cfg.Healthcheck {
		os.Exit(probe(cfg.Server.BindAddr))
	}

	if err := run(cfg); err != nil {
		log.Fatal(err)
	}
}

func run(cfg *config.Config) error {
	tracerImpl, shutdownTracer, err := setupTracer(cfg)
	if err != nil {
		return err
	}
	defer shutdownTracer()

	var transport http.RoundTripper
	if cfg.Tracer.Enabled {
		transport = otelhttp.NewTransport(http.DefaultTransport)
	} else {
		transport = http.DefaultTransport
	}

	gw, err := gateway.New(cfg.Gateway, transport)
	if err != nil {
		return fmt.Errorf("build gateway: %w", err)
	}
	defer gw.Close()

	app := newApp(cfg, gw, tracerImpl)

	errCh := make(chan error, 1)
	go func() {
		errCh <- app.Start()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
		defer cancel()
		return app.Shutdown(shutdownCtx)
	}
}

func setupTracer(cfg *config.Config) (trace.Tracer, func(), error) {
	if !cfg.Tracer.Enabled {
		return nil, func() {}, nil
	}

	tracerImpl, shutdown, err := zctracer.NewGRPCDefault(
		context.Background(), cfg.Tracer.ServiceName, cfg.Tracer.Endpoint, cfg.Tracer.Insecure,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("setup tracer: %w", err)
	}
	return tracerImpl, shutdown, nil
}

// newApp wires the zerohttp server, observability, health checks, and the
// gateway catch-all routes.
func newApp(cfg *config.Config, gw *gateway.Gateway, tracerImpl trace.Tracer) *zh.Server {
	metricsAddr := cfg.Metrics.Addr
	appCfg := zh.Config{
		Server: &http.Server{Addr: cfg.Server.BindAddr},
		Metrics: metrics.Config{
			Enabled:       new(true),
			Endpoint:      "/metrics",
			ServerAddr:    &metricsAddr,
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz"},
		},
	}
	if tracerImpl != nil {
		appCfg.Tracer = tracer.Config{TracerField: tracerImpl}
	}

	app := zh.New(appCfg)

	if cfg.Gateway.LoadShedding.Enabled {
		app.Use(loadshed.New(loadshed.Config{
			InitialLimit:  cfg.Gateway.LoadShedding.InitialLimit,
			MinLimit:      cfg.Gateway.LoadShedding.MinLimit,
			MaxLimit:      cfg.Gateway.LoadShedding.MaxLimit,
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz", "/metrics"},
		}))
	}

	healthcheck.New(app, healthcheck.Config{
		ReadinessHandler: readinessHandler(gw),
	})

	// The gateway owns every other path and method. GET also serves HEAD.
	app.GET("/{path...}", gw)
	app.POST("/{path...}", gw)
	app.PUT("/{path...}", gw)
	app.PATCH("/{path...}", gw)
	app.DELETE("/{path...}", gw)
	app.OPTIONS("/{path...}", gw)
	app.CONNECT("/{path...}", gw)

	return app
}

// readinessHandler reports ready only when every route has at least one
// healthy upstream.
func readinessHandler(gw *gateway.Gateway) zh.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		statuses := gw.Status(ctx)
		ready := len(statuses) > 0
		for _, status := range statuses {
			if !status.Healthy {
				ready = false
				break
			}
		}

		code := http.StatusOK
		if !ready {
			code = http.StatusServiceUnavailable
		}
		return zh.R.JSON(w, code, zh.M{"ready": ready, "routes": statuses})
	}
}

// probe checks the local liveness endpoint and returns a process exit code.
func probe(bindAddr string) int {
	host, port, err := net.SplitHostPort(bindAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid bind address %q: %v\n", bindAddr, err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/livez")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "unhealthy: status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
