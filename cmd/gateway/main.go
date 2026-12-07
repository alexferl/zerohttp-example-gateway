package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	zh "github.com/alexferl/zerohttp"
	"github.com/alexferl/zerohttp/healthcheck"
	"github.com/alexferl/zerohttp/metrics"
	"github.com/alexferl/zerohttp/middleware/loadshed"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
	"github.com/alexferl/zerohttp-example-gateway/internal/gateway"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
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
	gw, err := gateway.New(cfg.Gateway)
	if err != nil {
		return fmt.Errorf("build gateway: %w", err)
	}
	defer gw.Close()

	app := newApp(cfg, gw)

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

// newApp wires the zerohttp server, observability, health checks, and the
// gateway catch-all routes.
func newApp(cfg *config.Config, gw http.Handler) *zh.Server {
	metricsAddr := cfg.Metrics.Addr
	app := zh.New(zh.Config{
		Server: &http.Server{Addr: cfg.Server.BindAddr},
		Metrics: metrics.Config{
			Enabled:       new(true),
			Endpoint:      "/metrics",
			ServerAddr:    &metricsAddr,
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz"},
		},
	})

	if cfg.Gateway.LoadShedding.Enabled {
		app.Use(loadshed.New(loadshed.Config{
			InitialLimit:  cfg.Gateway.LoadShedding.InitialLimit,
			MinLimit:      cfg.Gateway.LoadShedding.MinLimit,
			MaxLimit:      cfg.Gateway.LoadShedding.MaxLimit,
			ExcludedPaths: []string{"/livez", "/readyz", "/startupz", "/metrics"},
		}))
	}

	healthcheck.New(app)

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
