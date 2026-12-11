include .env.docker
export

CONFIG ?= ./config/main.yaml

run:
	go run ./cmd -config=$(CONFIG)

test:
	go test ./... -race -cover

lint:
	golangci-lint run ./...

lint-fix:
	golangci-lint run --fix ./...

fmt:
	golangci-lint fmt ./...

install-hooks:
	git config core.hooksPath .githooks
	chmod +x .githooks/*

infra-up: db-up minio-up redis-up

infra-down: db-down minio-down redis-down

db-up:
	docker compose up -d postgres

db-down:
	docker compose down postgres

minio-up:
	docker compose up -d minio

minio-down:
	docker compose down minio

redis-up:
	docker compose up -d redis

redis-down:
	docker compose down redis

migrate-up:
	@make migrate-action action=up

migrate-down:
	@make migrate-action action=down

migrate-create:
	@if [ -z "$(seq)" ]; then \
		echo "Missing seq parameter. Example: make migrate-create seq=init"; \
		exit 1; \
	fi;

	docker compose run --rm postgres-migrate \
		create \
		-ext sql \
		-dir /migrations \
		-seq "$(seq)"

migrate-action:
	@docker compose run --rm postgres-migrate \
		-path /migrations \
		-database postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB}?sslmode=disable \
		"$(action)"

swagger-gen:
	@docker compose run --rm swagger \
		init \
		-g cmd/main.go \
		-o docs \
		--parseInternal \
		--parseDependency