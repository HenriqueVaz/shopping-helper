# Same verbs in every project: setup, test, lint, cover, run.
SHELL := /bin/bash
DATABASE_URL ?= postgres://postgres:postgres@localhost:55432/shopping?sslmode=disable
export DATABASE_URL

PY_COVER_MIN ?= 75

.PHONY: setup db db-stop test test-go test-py lint cover run

setup:
	cd backend && go mod download
	cd scraper && pip install -e ".[dev]"

db: ## throwaway Postgres 16 on :55432 for the tests
	docker run -d --rm --name shopping-test-db -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=shopping \
		-p 127.0.0.1:55432:5432 postgres:16 >/dev/null
	until docker exec shopping-test-db pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done

db-stop:
	docker stop shopping-test-db

test: test-go test-py

test-go:
	cd backend && go test ./...

test-py:
	cd scraper && pytest -q

lint: ## gofmt, go vet, staticcheck and the layer rules (depguard) via golangci-lint
	cd backend && golangci-lint run ./...

cover: ## coverage gates: Go domain 100%, Go total 90% and the .coverage-baseline.json ratchet
	cd backend && go test -coverpkg=./internal/... -coverprofile=coverage.out ./...
	python3 scripts/gocover.py backend/coverage.out
	cd scraper && pytest -q --cov=shopping_scraper --cov-report=term-missing:skip-covered --cov-fail-under=$(PY_COVER_MIN)

run:
	cd backend && go run ./cmd/api
