# backend/

Go module `github.com/HenriqueVaz/shopping-helper/backend`, four layers (enforced by depguard in
`.golangci.yml`):

| Package | Layer | Holds |
|---|---|---|
| `internal/domain` | domain | Product, Item, Comparison, Basket; pure rules (cheapest offer, validation, scraper health). Std lib only, no JSON tags |
| `internal/app` | application | `Shopping` use cases and the `Catalogue` / `Items` ports |
| `internal/adapters/postgres` | adapter | The only SQL. Implements both ports; also runs migrations |
| `internal/httpapi` | delivery | Routes, handlers and JSON DTOs (`dto.go` is the contract with `web/app.js`) |
| `cmd/api` | composition root | Wires Postgres → use cases → HTTP |

Testing:

- Domain and use cases: plain unit tests. Use cases run on the fakes in `internal/app/apptest`.
- Handlers: `handlers_test.go` on fakes; `e2e_test.go` through the router against Postgres.
- Adapter: `internal/adapters/postgres` tests against Postgres. `pgtest.DB(t)` gives each test its own
  migrated database, so packages can run in parallel.
- `make cover` fails below 100% domain, 90% total, or the `.coverage-baseline.json` ratchet.
