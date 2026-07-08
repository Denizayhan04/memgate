# Memgate developer commands.

BINARY := bin/memgate

.PHONY: build test migrate run up down clean

## build: compile the memgate binary
build:
	go build -o $(BINARY) ./cmd/memgate

## test: run all Go tests
test:
	go test ./...

## migrate: apply SQL migrations (needs MEMGATE_DATABASE_URL)
migrate:
	go run ./cmd/memgate migrate

## run: start the MCP server locally (needs MEMGATE_DATABASE_URL)
run:
	go run ./cmd/memgate serve

## up: start Postgres + Memgate via docker compose
up:
	docker compose up --build

## down: stop and remove docker compose services
down:
	docker compose down

## clean: remove build artifacts
clean:
	rm -rf bin
