DATABASE_URL ?= postgres://bus:bus_dev_password@localhost:5432/bustracker?sslmode=disable

.PHONY: tidy build run migrate-up migrate-down vet lint test test-integration check docker-up docker-down

tidy:
	go mod tidy

build:
	go build -trimpath -o bin/api ./cmd/api

run:
	go run ./cmd/api

migrate-up:
	migrate -path migrations -database "$(DATABASE_URL)" up

migrate-down:
	migrate -path migrations -database "$(DATABASE_URL)" down 1

vet:
	go vet ./...

lint:
	golangci-lint run ./...

test:
	go test -race -count=1 ./...

test-integration:
	go test -race -count=1 -tags=integration ./internal/repository/postgres/...

check: vet lint test

docker-up:
	docker compose -f deploy/docker-compose.yml up --build -d

docker-down:
	docker compose -f deploy/docker-compose.yml down -v