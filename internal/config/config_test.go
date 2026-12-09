package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexferl/zerohttp/zhtest"
)

const validConfig = `
[server]
bind_addr = "127.0.0.1:9099"
shutdown_timeout = "10s"

[metrics]
addr = "127.0.0.1:9091"

[[gateway.routes]]
name = "users"
path = "/users"
timeout = "5s"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"
weight = 3

[[gateway.routes.upstreams]]
url = "http://localhost:8082"

[gateway.routes.rate_limit]
enabled = true
rate = 10
window = "1m"

[gateway.routes.circuit_breaker]
enabled = true
`

func envName(key string) string {
	return strings.ToUpper(AppName) + "_" + key
}

// isolate runs the test in a temporary working directory and HOME, and clears
// environment variables that influence Load.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)

	for _, key := range []string{
		"CONFIG",
		"SERVER_BIND_ADDR", "SERVER_SHUTDOWN_TIMEOUT",
		"METRICS_ADDR",
		"TRACER_ENABLED", "TRACER_SERVICE_NAME", "TRACER_ENDPOINT", "TRACER_INSECURE",
		"GATEWAY_LOAD_SHEDDING_ENABLED", "GATEWAY_LOAD_SHEDDING_INITIAL_LIMIT",
		"GATEWAY_LOAD_SHEDDING_MIN_LIMIT", "GATEWAY_LOAD_SHEDDING_MAX_LIMIT",
	} {
		t.Setenv(envName(key), "")
	}

	return dir
}

func withArgs(t *testing.T, flags ...string) {
	t.Helper()
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = append([]string{AppName}, flags...)
}

func withConfigFile(t *testing.T, content string) {
	t.Helper()
	dir := isolate(t)
	zhtest.AssertNoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(content), 0o600))
}

func TestDefault(t *testing.T) {
	cfg := Default()

	zhtest.AssertEqual(t, ":8080", cfg.Server.BindAddr)
	zhtest.AssertEqual(t, 30*time.Second, cfg.Server.ShutdownTimeout)
	zhtest.AssertEqual(t, "127.0.0.1:9090", cfg.Metrics.Addr)
	zhtest.AssertFalse(t, cfg.Tracer.Enabled)
	zhtest.AssertEqual(t, AppName, cfg.Tracer.ServiceName)
	zhtest.AssertEqual(t, "localhost:4317", cfg.Tracer.Endpoint)
	zhtest.AssertTrue(t, cfg.Gateway.LoadShedding.Enabled)
	zhtest.AssertEqual(t, 100, cfg.Gateway.LoadShedding.InitialLimit)
	zhtest.AssertEqual(t, 10, cfg.Gateway.LoadShedding.MinLimit)
	zhtest.AssertEqual(t, 1000, cfg.Gateway.LoadShedding.MaxLimit)
}

func TestLoad_ConfigFile(t *testing.T) {
	withConfigFile(t, validConfig)
	withArgs(t)

	cfg, err := Load()
	zhtest.AssertNoError(t, err)

	zhtest.AssertEqual(t, "127.0.0.1:9099", cfg.Server.BindAddr)
	zhtest.AssertEqual(t, 10*time.Second, cfg.Server.ShutdownTimeout)
	zhtest.AssertEqual(t, "127.0.0.1:9091", cfg.Metrics.Addr)
	zhtest.AssertEqual(t, 1, len(cfg.Gateway.Routes))

	route := cfg.Gateway.Routes[0]
	zhtest.AssertEqual(t, "users", route.Name)
	zhtest.AssertEqual(t, "/users", route.Path)
	zhtest.AssertEqual(t, 2, len(route.Upstreams))
	zhtest.AssertEqual(t, "http://localhost:8081", route.Upstreams[0].URL)
	zhtest.AssertEqual(t, 3, route.Upstreams[0].Weight)
	zhtest.AssertEqual(t, 1, route.Upstreams[1].Weight)
	zhtest.AssertEqual(t, 5*time.Second, route.Timeout)
	zhtest.AssertEqual(t, 10, route.RateLimit.Rate)
	zhtest.AssertEqual(t, time.Minute, route.RateLimit.Window)

	// Route-level defaults are applied after unmarshalling.
	zhtest.AssertEqual(t, "round_robin", route.LoadBalancer)
	zhtest.AssertEqual(t, "none", route.Auth.Type)
	zhtest.AssertEqual(t, 10*time.Second, route.HealthCheck.Interval)
	zhtest.AssertEqual(t, 2*time.Second, route.HealthCheck.Timeout)
	zhtest.AssertEqual(t, "/health", route.HealthCheck.Path)
	zhtest.AssertEqual(t, 5, route.CircuitBreaker.FailureThreshold)
	zhtest.AssertEqual(t, 30*time.Second, route.CircuitBreaker.RecoveryTimeout)
	zhtest.AssertEqual(t, 3, route.CircuitBreaker.SuccessThreshold)
}

func TestLoad_FlagsOverrideFile(t *testing.T) {
	withConfigFile(t, validConfig)
	withArgs(t, "--bind-addr", "0.0.0.0:8080", "--metrics-addr", "0.0.0.0:9092")

	cfg, err := Load()
	zhtest.AssertNoError(t, err)

	zhtest.AssertEqual(t, "0.0.0.0:8080", cfg.Server.BindAddr)
	zhtest.AssertEqual(t, "0.0.0.0:9092", cfg.Metrics.Addr)
}

func TestLoad_EnvOverridesFile(t *testing.T) {
	withConfigFile(t, validConfig)
	withArgs(t)
	t.Setenv(envName("SERVER_BIND_ADDR"), "0.0.0.0:7777")

	cfg, err := Load()
	zhtest.AssertNoError(t, err)

	zhtest.AssertEqual(t, "0.0.0.0:7777", cfg.Server.BindAddr)
}

func TestLoad_ExplicitConfigPath(t *testing.T) {
	dir := isolate(t)
	path := filepath.Join(dir, "gateway.toml")
	zhtest.AssertNoError(t, os.WriteFile(path, []byte(validConfig), 0o600))
	withArgs(t, "--config", path)

	cfg, err := Load()
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, "127.0.0.1:9099", cfg.Server.BindAddr)
}

func TestLoad_ConfigPathFromEnv(t *testing.T) {
	dir := isolate(t)
	path := filepath.Join(dir, "gateway.toml")
	zhtest.AssertNoError(t, os.WriteFile(path, []byte(validConfig), 0o600))
	t.Setenv(envName("CONFIG"), path)
	withArgs(t)

	cfg, err := Load()
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, "127.0.0.1:9099", cfg.Server.BindAddr)
}

func TestLoad_FileFromHomeConfig(t *testing.T) {
	dir := isolate(t)
	homeConfig := filepath.Join(dir, ".config", AppName)
	zhtest.AssertNoError(t, os.MkdirAll(homeConfig, 0o700))
	zhtest.AssertNoError(t, os.WriteFile(filepath.Join(homeConfig, "config.toml"), []byte(validConfig), 0o600))
	withArgs(t)

	cfg, err := Load()
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, "127.0.0.1:9099", cfg.Server.BindAddr)
}

func TestLoad_Help(t *testing.T) {
	isolate(t)
	withArgs(t, "--help")

	_, err := Load()
	if !errors.Is(err, ErrHelp) {
		t.Fatalf("Load error = %v, want ErrHelp", err)
	}
}

func TestLoad_MissingExplicitFile(t *testing.T) {
	dir := isolate(t)
	withArgs(t, "--config", filepath.Join(dir, "missing.toml"))

	_, err := Load()
	zhtest.AssertErrorContains(t, err, "read config file")
}

func TestLoad_ShippedConfigFiles(t *testing.T) {
	for _, name := range []string{"config.example.toml", "config.docker.toml"} {
		path, err := filepath.Abs(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		t.Run(name, func(t *testing.T) {
			isolate(t)
			withArgs(t, "--config", path)

			cfg, err := Load()
			zhtest.AssertNoError(t, err)
			zhtest.AssertNotEmpty(t, cfg.Server.BindAddr)
		})
	}
}

func TestLoad_RejectsNonTOMLConfig(t *testing.T) {
	dir := isolate(t)
	path := filepath.Join(dir, "config.yaml")
	zhtest.AssertNoError(t, os.WriteFile(path, []byte("server:\n  bind_addr: :8080\n"), 0o600))
	withArgs(t, "--config", path)

	_, err := Load()
	zhtest.AssertErrorContains(t, err, ".toml")
}

func TestLoad_RequiresRoutes(t *testing.T) {
	isolate(t)
	withArgs(t, "--bind-addr", "127.0.0.1:8080")

	_, err := Load()
	zhtest.AssertError(t, err)
	zhtest.AssertErrorContains(t, err, "at least one route")
}

func TestLoad_InvalidRoutes(t *testing.T) {
	tests := []struct {
		name    string
		content string
		errPart string
	}{
		{
			name: "missing name",
			content: `
[[gateway.routes]]
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"
`,
			errPart: "name is required",
		},
		{
			name: "bad path",
			content: `
[[gateway.routes]]
name = "users"
path = "users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"
`,
			errPart: "must start with /",
		},
		{
			name: "bad upstream",
			content: `
[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "localhost:8081"
`,
			errPart: "invalid URL",
		},
		{
			name: "bad load balancer",
			content: `
[[gateway.routes]]
name = "users"
path = "/users"
load_balancer = "sticky"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"
`,
			errPart: "load_balancer",
		},
		{
			name: "jwt without key material",
			content: `
[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[gateway.routes.auth]
type = "jwt"
`,
			errPart: "exactly one of secret or jwks_file",
		},
		{
			name: "api key without keys",
			content: `
[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[gateway.routes.auth]
type = "api_key"
`,
			errPart: "must contain at least one key",
		},
		{
			name: "unknown auth type",
			content: `
[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[gateway.routes.auth]
type = "oauth"
`,
			errPart: "auth.type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withConfigFile(t, tt.content)
			withArgs(t)

			_, err := Load()
			zhtest.AssertError(t, err)
			zhtest.AssertErrorContains(t, err, tt.errPart)
		})
	}
}

func TestLoad_AuthDefaults(t *testing.T) {
	content := `
[[gateway.routes]]
name = "internal"
path = "/internal"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[gateway.routes.auth]
type = "api_key"

[gateway.routes.auth.api_key]
keys = ["secret"]

[[gateway.routes]]
name = "jwt"
path = "/jwt"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[gateway.routes.auth]
type = "jwt"

[gateway.routes.auth.jwt]
secret = "top-secret"
`
	withConfigFile(t, content)
	withArgs(t)

	cfg, err := Load()
	zhtest.AssertNoError(t, err)

	zhtest.AssertEqual(t, "X-API-Key", cfg.Gateway.Routes[0].Auth.APIKey.Header)
	zhtest.AssertEqual(t, []string{"secret"}, cfg.Gateway.Routes[0].Auth.APIKey.Keys)
	zhtest.AssertEqual(t, []string{"sub"}, cfg.Gateway.Routes[1].Auth.JWT.RequiredClaims)
}

func TestLoad_InvalidLoadShedding(t *testing.T) {
	content := `
[gateway.load_shedding]
enabled = true
initial_limit = 5
min_limit = 10
max_limit = 20

[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"
`
	withConfigFile(t, content)
	withArgs(t)

	_, err := Load()
	zhtest.AssertError(t, err)
	zhtest.AssertErrorContains(t, err, "min_limit <= initial_limit <= max_limit")
}

func TestLoad_DuplicateRoute(t *testing.T) {
	content := `
[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8081"

[[gateway.routes]]
name = "users"
path = "/users"

[[gateway.routes.upstreams]]
url = "http://localhost:8082"
`
	withConfigFile(t, content)
	withArgs(t)

	_, err := Load()
	zhtest.AssertError(t, err)
	zhtest.AssertErrorContains(t, err, "duplicated")
	zhtest.AssertErrorContains(t, err, "duplicates host")
}
