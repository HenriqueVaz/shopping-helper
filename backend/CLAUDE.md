# backend/

Go module `github.com/HenriqueVaz/shopping-helper/backend`.

- `internal/match` is the pure comparison core (cheapest offer, basket, suggestions). Keep it free of I/O.
- `internal/store` is the only package that talks to Postgres. `internal/api` holds the HTTP handlers.
- Integration tests read `DATABASE_URL`; migrations are applied from `../db/migrations` in tests.
- `gofmt` and `go vet` must be clean; run `make lint` from the repo root.
