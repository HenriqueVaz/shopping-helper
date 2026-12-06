# AGENTS.md

Shopping Helper compares daily supermarket prices in Portugal (Continente, Auchan, Pingo Doce, Lidl)
for the products you usually buy. A scraper fills Postgres; a Go API and a static web UI read it.
Product detail and how to run it with Docker live in [README.md](README.md); this file is the
working agreement for agents and humans changing the code.

## Layout

```
backend/   Go 1.25, one binary `shopping`: JSON API + web/ (serve), scraper and scheduler (daemon,
           index, prices, scrape), migrations (migrate). Four layers, see backend/CLAUDE.md
web/       Static HTML + vanilla JS, no build step (talks to /api)
db/        SQL migrations (applied in name order by the API) and demo seed data
```

Nested instructions: [backend/CLAUDE.md](backend/CLAUDE.md).

## Commands

Run everything from the repository root. The same targets run in CI.

| Task | Command |
|---|---|
| Install toolchains' dependencies | `make setup` |
| Start a throwaway Postgres for tests | `make db` (Docker) or export your own `DATABASE_URL` |
| All tests | `make test` |
| Format, vet, lint and layer rules (golangci-lint v2) | `make lint` |
| Coverage gates (Go domain 100%, total 90%, ratchet) | `make cover` |
| Run the API and UI on :8080 | `make run` |
| Build `bin/shopping` | `make build` |
| Parse one live product page | `bin/shopping scrape URL` |

Tests that touch Postgres are skipped when `DATABASE_URL` is unset. Before you say a change is done,
run them with a database: a skipped integration test proves nothing. The database needs the
`pg_trgm` and `unaccent` extensions (stock `postgres:16` images have them), and the Go tests need a
user that may create databases: each test gets its own copy of a migrated template.

## Architecture and testing

Layers, the dependency rule, TDD and money/time rules come from the shared harness plugin
(`harness@ai-harness`): see `/harness:clean-architecture`, `/harness:tdd-feature` and
`/harness:money-and-time`. Project-specific rules:

- Handlers and CLI commands only parse input, call one use case and map the result.
- Only the Postgres adapter writes SQL. The item-matching rules live in SQL functions
  (`db/migrations/002`–`004`) and are covered by integration tests, not mocks.
- Pack sizes and unit prices are normalised to `kg`, `l` or `un`. Prices, pack sizes, totals and
  savings are euros or amounts in the exact `domain.Decimal` (four places) from the scraper to
  the JSON; never hold money in a float. Postgres numerics are read as `::text`.
- The scheduler reasons in Europe/Lisbon local time; stored timestamps are UTC.
- Coverage never drops below `.coverage-baseline.json` (`/harness:coverage-ratchet`).

## Database and migrations

- Add a new numbered file in `db/migrations/` (`005_short_name.sql`); never edit an applied one.
- Migrations must be idempotent (`IF NOT EXISTS`, `CREATE OR REPLACE`): tests re-apply them.
- After a schema change, add or update an integration test that exercises the new column or function.

## Scraping etiquette

- Only sitemaps and product pages; store search pages are disallowed by robots.txt.
- One request at a time per store with a delay; stop after repeated bot checks. Never add proxies,
  user-agent rotation or anything that hides who we are.
- Parser changes start with a saved page in `backend/internal/adapters/stores/testdata/` and a
  failing test (project skills: `add-store`, `fix-broken-parser`).
- Live checks against real sites run on a schedule (`.github/workflows/live-smoke.yml`), never in
  the pull-request gate.

## Never

- Commit `.env` files, database dumps or real credentials.
- Weaken, skip or delete a test to make CI green.
- Change the JSON shape of `/api/*` without updating `web/app.js` in the same change.
- Run `db/seed_demo.sql` against a database you care about: it wipes everything.

## Pull requests

Small and focused, one concern each. CI must pass: lint, tests against Postgres, coverage gate.
