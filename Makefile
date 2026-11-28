SHELL := bash

PROJECT := keyloop
ROOTDIR := $(shell pwd)

DB_PORT ?= 55432
DATABASE_URL ?= postgres://postgres:postgres@localhost:$(DB_PORT)/keyloop?sslmode=disable
COMPOSE ?= docker compose
DB_SERVICE ?= db
STEPS ?= 1
HARNESS_PORT ?= 18080

.PHONY: all build lint test test-db clean \
	db db-up db-down db-reset migrate-up migrate-down migrate-status migrate-version migrate-new help \
	server harness openapi openapi-check

all: lint build test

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
	DATABASE_URL="$(DATABASE_URL)" go test -p 1 ./... -vet=off -run '$(RUN)'

# Start Postgres, wait for its healthcheck, then apply every pending migration.
db: db-up

db-up:
	DB_PORT=$(DB_PORT) $(COMPOSE) up -d --wait $(DB_SERVICE)
	@$(MAKE) migrate-up DATABASE_URL="$(DATABASE_URL)"
	@echo "database ready at $(DATABASE_URL)"

db-down:
	$(COMPOSE) down

# Drop the volume and recreate a fully migrated database.
db-reset:
	$(COMPOSE) down -v
	@$(MAKE) db-up

migrate-up:
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/migrate -cmd up

migrate-down:
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/migrate -cmd down -steps $(STEPS)

migrate-status:
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/migrate -cmd status

migrate-version:
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/migrate -cmd version

# Create an empty Goose migration: make migrate-new name=create_appointments
migrate-new:
	@test -n "$(name)" || (echo "usage: make migrate-new name=<snake_case_name>" >&2; exit 1)
	@last=$$(ls migrations/*.sql 2>/dev/null | sed 's|.*/||' | cut -d_ -f1 | sort -n | tail -1); \
	next=$$(printf "%05d" $$((10#$${last:-0} + 1))); \
	file="migrations/$${next}_$(name).sql"; \
	printf -- '-- +goose Up\n\n-- +goose Down\n' > "$$file"; \
	echo "created $$file"

test-db: db-up
	TEST_DATABASE_URL="$(DATABASE_URL)" go test ./db/...

clean:
	go clean -testcache
	rm -rf bin

server:   ## run the REST API
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/server

harness: db-up  ## start the server, run the client harness, and stop the server
	@PORT="$(HARNESS_PORT)" DATABASE_URL="$(DATABASE_URL)" ./scripts/harness.sh

openapi:  ## regenerate the OpenAPI document
	@go run ./cmd/openapi -out openapi/openapi.json

openapi-check:  ## verify openapi/openapi.json is current
	@tmp=$$(mktemp); \
	go run ./cmd/openapi -out "$$tmp"; \
	diff -u openapi/openapi.json "$$tmp"; \
	rm -f "$$tmp"

help:
	@echo "make build            compile every package"
	@echo "make server           run the REST API"
	@echo "make harness          start the server, run the client harness, and stop the server"
	@echo "make openapi          regenerate openapi/openapi.json from the routes"
	@echo "make openapi-check    verify openapi/openapi.json is current"
	@echo "make lint             format, tidy modules, and vet"
	@echo "make test             run tests (RUN=<TestName> for one test)"
	@echo "make db               alias for db-up"
	@echo "make db-up            start Postgres and apply migrations"
	@echo "make db-down          stop the Postgres container"
	@echo "make db-reset         drop the volume and recreate a migrated database"
	@echo "make migrate-up       apply pending migrations"
	@echo "make migrate-down     roll back STEPS migrations (default 1)"
	@echo "make migrate-status   show applied and pending migrations"
	@echo "make migrate-version  show the current migration version"
	@echo "make migrate-new      create a migration (name=<snake_case_name>)"
	@echo "make test-db          start Postgres, migrate, and run database tests"
	@echo "make clean            remove test cache and build output"
