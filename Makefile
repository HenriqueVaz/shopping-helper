# Same verbs in every project: setup, test, lint, cover, run.
SHELL := /bin/bash
DATABASE_URL ?= postgres://postgres:postgres@localhost:55432/shopping?sslmode=disable
export DATABASE_URL

.PHONY: setup db db-stop test lint cover run build

setup:
	cd backend && go mod download

db: ## throwaway Postgres 16 on :55432 for the tests
	docker run -d --rm --name shopping-test-db -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=shopping \
		-p 127.0.0.1:55432:5432 postgres:16 >/dev/null
	until docker exec shopping-test-db pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done

db-stop:
	docker stop shopping-test-db

test:
	cd backend && go test ./...

lint: ## gofmt, go vet, staticcheck and the layer rules (depguard) via golangci-lint
	cd backend && golangci-lint run ./...

cover: ## coverage gates: Go domain 100%, Go total 90% and the .coverage-baseline.json ratchet
	cd backend && go test -coverpkg=./internal/... -coverprofile=coverage.out ./...
	python3 scripts/gocover.py backend/coverage.out

build: ## one binary: serve, daemon, index, prices, scrape, migrate, sitemaps
	cd backend && go build -o ../bin/shopping ./cmd/shopping

run: ## API and UI on :8080 (applies migrations)
	cd backend && go run ./cmd/shopping serve
