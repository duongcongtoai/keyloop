SHELL := bash

PROJECT := keyloop
ROOTDIR := $(shell pwd)

DB_PORT ?= 55432
DATABASE_URL ?= postgres://postgres:postgres@localhost:$(DB_PORT)/keyloop?sslmode=disable
COMPOSE ?= docker compose
DB_SERVICE ?= db
STEPS ?= 1

# Coverage profiles: make_test.out comes from `make test`, COVER_HARNESS from the
# server the harness builds with `-cover`, COVER_COMBINED from merging the two.
COVER_HARNESS ?= cover-harness.out
COVER_COMBINED ?= cover-combined.out
COVER_BASIC_TEST ?= cover-basic.out

.PHONY: all build lint test test-db clean \
	db db-up db-down db-reset migrate-up migrate-down migrate-status migrate-version migrate-new help \
	server seed harness openapi cover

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
	DATABASE_URL="$(DATABASE_URL)" go test -p 1 ./... -vet=off -run '$(RUN)' -coverpkg=./scheduler/... -coverprofile $(COVER_BASIC_TEST)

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

# Seeding is explicit: the API server never writes the development data.
seed: db-up  ## apply migrations and seed the development data
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/seed

# Go owns the whole gate: build the server, pick a free loopback port, wait for
# /health, run the eight scenarios, and shut the server down again.
harness: db-up seed  ## build, start, run the eight scenarios, and stop the server
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/harness

# Coverage is measured twice and merged once: `make test` writes $(COVER_BASIC), the
# harness writes $(COVER_HARNESS) from the instrumented server it manages, and
# cmd/covermerge folds the two text profiles into $(COVER_COMBINED).
cover: db-up seed  ## run the tests and the harness, and merge their coverage
	@$(MAKE) test
	@DATABASE_URL="$(DATABASE_URL)" go run ./cmd/harness -coverprofile $(COVER_HARNESS)
	@go run ./cmd/covermerge -o $(COVER_COMBINED) $(COVER_BASIC) $(COVER_HARNESS)
	@go tool cover -func=$(COVER_COMBINED) | tail -1

openapi:  ## regenerate the OpenAPI document
	@go run ./cmd/openapi -out openapi/openapi.json


help:
	@echo "make build            compile every package"
	@echo "make server           run the REST API"
	@echo "make seed             apply migrations and seed the development data"
	@echo "make harness          build, start, run the eight scenarios, and stop the server"
	@echo "make cover            merge the unit-test and harness coverage profiles and print the total"
	@echo "make openapi          regenerate openapi/openapi.json from the routes"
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
