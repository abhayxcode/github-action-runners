.PHONY: deps run dev dev-down migrate-up migrate-down test build build-hostagent tidy

deps:
	go mod tidy
	@which goose >/dev/null 2>&1 || go install github.com/pressly/goose/v3/cmd/goose@latest

dev:
	docker compose up -d
	@echo "postgres: localhost:5434  redis: localhost:6380"

dev-down:
	docker compose down

migrate-up:
	goose -dir migrations postgres "$$DATABASE_URL" up

migrate-down:
	goose -dir migrations postgres "$$DATABASE_URL" down

run:
	go run ./cmd/controlplane

build:
	mkdir -p bin
	go build -o bin/controlplane ./cmd/controlplane

# Cross-compile hostagent for the bare-metal Linux target. Override GOARCH for arm64.
build-hostagent:
	mkdir -p bin
	GOOS=linux GOARCH=$${GOARCH:-amd64} CGO_ENABLED=0 go build -o bin/hostagent ./cmd/hostagent

test:
	go test ./...

tidy:
	go mod tidy
