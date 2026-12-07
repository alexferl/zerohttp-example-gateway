# zerohttp-example-gateway

An API gateway example built with [zerohttp](https://github.com/alexferl/zerohttp). It routes requests to upstream pools and composes resilience and observability middleware around each route.

## What it demonstrates

- Config-driven host/path routing with per-route upstream pools
- Load balancing (round-robin, random, least connections) and upstream health checks
- Per-route timeouts, circuit breaking, and rate limiting
- Adaptive load shedding
- Prometheus metrics on a dedicated listener and health endpoints
- Graceful shutdown and a distroless container image

## Architecture

```
client ──► gateway (zerohttp)
              ├── /users  ──► upstream pool: LB + health checks + timeout + breaker + rate limit
              ├── /orders ──► upstream pool
              └── /livez, /readyz, /startupz, :9090/metrics
```

## Quick start

Run two demo upstreams and the gateway:

```bash
# terminal 1
go run ./cmd/upstream --bind-addr :8081 --name upstream-a

# terminal 2
go run ./cmd/upstream --bind-addr :8082 --name upstream-b

# terminal 3
go run ./cmd/gateway --config config.example.yaml
```

```bash
curl -s localhost:8080/users/1
# {"method":"GET","path":"/users/1","query":"","upstream":"upstream-a"}

curl -si localhost:8080/users/2 | head -5   # X-Gateway-Route: users, X-Upstream: upstream-b
curl -si localhost:8080/nope                # 404 problem detail
```

Demo the resilience policies with the upstream's query parameters:

```bash
# Request timeout (route timeout is 5s in config.example.yaml)
curl -si 'localhost:8080/users?delay=6s'

# Simulated upstream failures; the circuit breaker opens after 5
curl -si 'localhost:8080/users?fail=1'
curl -si 'localhost:8080/users?fail=1'      # 503 once the breaker is open
```

## Configuration

See [`config.example.yaml`](config.example.yaml). Routes are matched in order. `path` is a prefix on segment boundaries (`/users` matches `/users` and `/users/123`, but not `/users-admin`), and an optional `host` scopes a route to a hostname.

| Key | Description | Default |
|---|---|---|
| `server.bind_addr` | HTTP listen address | `:8080` |
| `server.shutdown_timeout` | Graceful shutdown timeout | `30s` |
| `metrics.addr` | Prometheus listener | `127.0.0.1:9090` |
| `gateway.load_shedding.*` | Adaptive load shedding | enabled |
| `routes[].upstreams` | One or more upstream base URLs | required |
| `routes[].load_balancer` | `round_robin`, `random`, `least_connections` | `round_robin` |
| `routes[].strip_prefix` | Prefix removed before proxying | none |
| `routes[].timeout` | Per-request timeout (`504` on expiry) | `30s` |
| `routes[].health_check` | Upstream health check interval/timeout/path | `10s` / `2s` / `/health` |
| `routes[].rate_limit` | Per-route in-memory rate limit | disabled; `100/m` when enabled |
| `routes[].circuit_breaker` | Per-route circuit breaker | disabled; 5 failures / 30s / 3 successes when enabled |

Configuration priority: flags > `GATEWAY_*` environment variables > config file > defaults. Routes are defined in the config file.

## Docker

```bash
docker compose up --build
curl -s localhost:8080/users/1
```

The image builds both the gateway and the demo upstream; the Compose file runs one gateway and two upstreams.

## Observability

- `/livez`, `/readyz`, `/startupz` — health endpoints
- `:9090/metrics` — Prometheus metrics, including `gateway_requests_total{route=...}`
- Structured request logs from zerohttp's default middleware

## Notes

- Rate limits are per gateway instance and in memory. For a fleet, use the Redis store from [zerohttp-contrib](https://github.com/alexferl/zerohttp-contrib) (`middleware/ratelimit`).
- This example serves plain HTTP; terminate TLS at the gateway or in front of it.
- Upstream health checks remove failing backends from rotation, but in-flight requests are not retried.
- The demo upstream's `fail=1` and `delay=...` query parameters exist only to demonstrate the gateway policies.
