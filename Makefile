.PHONY: help fmt lint test audit run run-upstream-a run-upstream-b compose-up compose-down docker-build

.DEFAULT: help
help:
	@echo "make fmt"
	@echo "	fix code format issues"
	@echo "make lint"
	@echo "	run lint checks"
	@echo "make test"
	@echo "	run tests with the race detector"
	@echo "make audit"
	@echo "	run dependency and vulnerability checks"
	@echo "make run"
	@echo "	run the gateway with config.example.yaml"
	@echo "make run-upstream-a"
	@echo "	run the first demo upstream on :8081"
	@echo "make run-upstream-b"
	@echo "	run the second demo upstream on :8082"
	@echo "make compose-up"
	@echo "	run the gateway and demo upstreams in Docker"
	@echo "make compose-down"
	@echo "	stop the Docker services"
	@echo "make docker-build"
	@echo "	build the Docker image"

GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

fmt:
	$(GOLANGCI_LINT) fmt

lint:
	$(GOLANGCI_LINT) run

test:
	go test -race -count=1 -shuffle=on ./...

audit:
	go mod verify
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

run:
	go run ./cmd/gateway --config config.example.yaml

run-upstream-a:
	go run ./cmd/upstream --bind-addr :8081 --name upstream-a

run-upstream-b:
	go run ./cmd/upstream --bind-addr :8082 --name upstream-b

compose-up:
	docker compose up --build

compose-down:
	docker compose down

docker-build:
	docker build -t zerohttp-gateway .
