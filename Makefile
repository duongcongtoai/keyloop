SHELL := bash

PROJECT := keyloop
ROOTDIR := $(shell pwd)

# DATABASE_URL is the only database knob; the dev port is fixed in docker-compose.yml.
DATABASE_URL ?= postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable
COMPOSE ?= docker compose
DB_SERVICE ?= db
STACK_SERVICE ?= server
METRICS_SERVICE ?= prometheus
JAEGER_SERVICE ?= jaeger
PROMETHEUS_PORT ?= 9090
API_PORT ?= 8081
JAEGER_PORT ?= 16686
OTLP_PORT ?= 4318
export PROMETHEUS_PORT
export API_PORT
export JAEGER_PORT OTLP_PORT
STEPS ?= 1

# Coverage profiles: $(COVER_BASIC_TEST) / cover-basic.out comes from `make test`,
# COVER_HARNESS from the server the harness builds with `-cover`, and
# COVER_COMBINED from merging the two.
COVER_HARNESS ?= cover-harness.out
COVER_COMBINED ?= cover-combined.out
COVER_BASIC_TEST ?= cover-basic.out

# Coverage scope: everything under internal/ (the domain plus its harness and
# seed tooling). Override to compare scopes, e.g.
#   make test COVERPKG=./internal/scheduler/...
COVERPKG ?= ./internal/...

# The build/test chain is active, plus the stack wrappers up and down.
.PHONY: build lint test \
	db-up db-down db-reset migrate-up migrate-new seed harness cover openapi up down help

build:
	go build ./...

lint:
	gofmt -w .
	go mod tidy
	go vet ./...

# Standard test entry point: RUN=<TestName> make test
RUN ?= .

test:
	go clean -testcache
	DATABASE_URL="$(DATABASE_URL)" go test -p 8 ./... -vet=off -run '$(RUN)' -coverpkg=$(COVERPKG) -coverprofile $(COVER_BASIC_TEST)

# Start Postgres, wait for its healthcheck, then apply every pending migration.
db-up:
	$(COMPOSE) up -d --wait $(DB_SERVICE)
	@$(MAKE) migrate-up DATABASE_URL="$(DATABASE_URL)"
	@echo "database ready at $(DATABASE_URL)"

db-down:
	$(COMPOSE) down

# Drop the Postgres and Prometheus volumes, then recreate a fully migrated database.
db-reset:
	$(COMPOSE) down -v
	@$(MAKE) db-up

migrate-up:
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/migrate -cmd up

# Create an empty Goose migration: make migrate-new name=create_appointments
migrate-new:
	@test -n "$(name)" || (echo "usage: make migrate-new name=<snake_case_name>" >&2; exit 1)
	@last=$$(ls migrations/*.sql 2>/dev/null | sed 's|.*/||' | cut -d_ -f1 | sort -n | tail -1); \
	next=$$(printf "%05d" $$((10#$${last:-0} + 1))); \
	file="migrations/$${next}_$(name).sql"; \
	printf -- '-- +goose Up\n\n-- +goose Down\n' > "$$file"; \
	echo "created $$file"

# Seeding is explicit and host-side: it needs only Postgres from Docker, so no
# keyloop/server image has to be built. The API server never seeds on boot.
seed: db-up  ## apply migrations and seed the development data
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/seed

# Go owns the whole gate: build the server, pick a free loopback port, wait for
# /health, run the eight scenarios, and shut the server down again.
harness: db-up seed  ## build, start, run the eight scenarios, and stop the server
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/harness

# Coverage is measured twice and merged once: `make test` writes $(COVER_BASIC_TEST), the
# harness writes $(COVER_HARNESS) from the instrumented server it manages, and
# cmd/covermerge folds the two text profiles into $(COVER_COMBINED).
cover: db-up seed  ## run the tests and the harness, and merge their coverage
	@$(MAKE) test
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/harness -coverprofile $(COVER_HARNESS)
	@go run ./cmd/covermerge -o $(COVER_COMBINED) $(COVER_BASIC_TEST) $(COVER_HARNESS)
	@go tool cover -func=$(COVER_COMBINED) | tail -1

openapi:  ## regenerate the OpenAPI document
	@go run ./cmd/openapi -out openapi/openapi.json

help:
	@echo "make build            compile every package"
	@echo "make lint             format, tidy modules, and vet"
	@echo "make test             run tests (RUN=<TestName> for one test)"
	@echo "make db-up            start Postgres and apply migrations"
	@echo "make db-down          stop Postgres, the API server, Prometheus, and Jaeger"
	@echo "make db-reset         drop the Postgres and Prometheus volumes and rebuild the database"
	@echo "make up               build the image and start db, server, prometheus, and jaeger"
	@echo "make down             stop the server, prometheus, and jaeger containers"
	@echo "make migrate-up       apply pending migrations"
	@echo "make migrate-new      create an empty Goose migration (name=<snake_case_name>)"
	@echo "make seed             apply migrations and seed the development data"
	@echo "make harness          build, start, run the eight scenarios, and stop the server"
	@echo "make cover            merge the unit-test and harness coverage profiles and print the total"
	@echo "make help             list the available targets"
	@echo "make openapi          generate openapi doc"

up:   ## build the server image and start db, server, prometheus, and jaeger
	@$(MAKE) db-up
	$(COMPOSE) up -d --build --wait $(STACK_SERVICE) $(METRICS_SERVICE) $(JAEGER_SERVICE)
	@health=; last_error=; \
	for attempt in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do \
		targets=$$(curl -fsS "http://localhost:$(PROMETHEUS_PORT)/api/v1/targets" 2>/dev/null); \
		health=$$(printf '%s\n' "$$targets" | grep -o '"health":"[a-z]*"' | head -1 | cut -d'"' -f4); \
		last_error=$$(printf '%s\n' "$$targets" | grep -o '"lastError":"[^,]*' | head -1 | sed -e 's/^"lastError":"//' -e 's/"$$//' | tr -d '\\'); \
		if [ "$$health" = up ]; then break; fi; \
		case "$$last_error" in *404*) break ;; esac; \
		sleep 2; \
	done; \
	echo "prometheus target keyloop: $${health:-unreachable}"; \
	if [ "$$health" != up ]; then \
		echo "last error: $${last_error:-prometheus unreachable}"; \
		echo "not up: the server must expose GET /metrics (internal/scheduler/metrics.go)"; \
		exit 1; \
	fi

down: ## stop the server, prometheus, and jaeger containers, keep Postgres running
	$(COMPOSE) down $(STACK_SERVICE) $(METRICS_SERVICE) $(JAEGER_SERVICE)
