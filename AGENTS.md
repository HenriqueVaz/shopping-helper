# AGENTS.md

Shopping Helper compares daily supermarket prices in Portugal (Continente, Auchan, Pingo Doce, Lidl)
for the products you usually buy. A scraper fills Postgres; a Go API and a static web UI read it.
Product detail and how to run it with Docker live in [README.md](README.md); this file is the
working agreement for agents and humans changing the code.

## Layout

```
backend/   Go 1.25 JSON API (net/http) that also serves web/; owns the migrations
scraper/   Python scraper: store parsers, sitemap indexer, scheduler (writes to Postgres)
web/       Static HTML + vanilla JS, no build step (talks to /api)
db/        SQL migrations (applied in name order by the API) and demo seed data
```

Nested instructions: [backend/CLAUDE.md](backend/CLAUDE.md), [scraper/CLAUDE.md](scraper/CLAUDE.md).

## Commands

Run everything from the repository root. The same targets run in CI.

| Task | Command |
|---|---|
| Install toolchains' dependencies | `make setup` |
| Start a throwaway Postgres for tests | `make db` (Docker) or export your own `DATABASE_URL` |
| All tests | `make test` |
| Format, vet and lint | `make lint` |
| Coverage report and gate | `make cover` |
| Run the API and UI on :8080 | `make run` |

Tests that touch Postgres are skipped when `DATABASE_URL` is unset. Before you say a change is done,
run them with a database: a skipped integration test proves nothing. The database needs the
`pg_trgm` and `unaccent` extensions (stock `postgres:16` images have them).

## Architecture rules

The target is four layers per bounded context, dependencies pointing inward only:

1. **Domain**: entities, value objects and pure rules. Standard library only; no SQL, HTTP, JSON tags.
2. **Application**: one use case per function, plus the ports (interfaces) it needs.
3. **Adapters**: Postgres repositories, store parsers, HTTP fetcher. Implement application ports.
4. **Delivery**: HTTP handlers, CLI commands, and the composition root that wires it all.

Rules that always apply:

- Handlers and CLI commands only parse input, call one use case, and map the result. Business
  decisions never live there.
- Only the Postgres adapter writes SQL. Matching rules that live in SQL functions
  (`db/migrations/002`–`004`) are covered by integration tests, not by mocks.
- Write the failing test first, at the lowest layer that can express the behaviour.

## Money, units and time

- Prices are euros. Never compute money with binary floats in new code; use exact decimals.
- Pack sizes and unit prices are normalised to `kg`, `l` or `un` (see the units parser).
- Timestamps are `timestamptz` in UTC. The scheduler reasons in Europe/Lisbon local time.

## Database and migrations

- Add a new numbered file in `db/migrations/` (`005_short_name.sql`); never edit an applied one.
- Migrations must be idempotent (`IF NOT EXISTS`, `CREATE OR REPLACE`): tests re-apply them.
- After a schema change, add or update an integration test that exercises the new column or function.

## Scraping etiquette

- Only sitemaps and product pages; store search pages are disallowed by robots.txt.
- One request at a time per store with a delay; stop after repeated bot checks. Never add proxies,
  user-agent rotation or anything that hides who we are.
- Parser changes start with a saved page in the fixtures folder and a failing test.
- Live checks against real sites run on a schedule (`.github/workflows/live-smoke.yml`), never in
  the pull-request gate.

## Never

- Commit `.env` files, database dumps or real credentials.
- Weaken, skip or delete a test to make CI green.
- Change the JSON shape of `/api/*` without updating `web/app.js` in the same change.
- Run `db/seed_demo.sql` against a database you care about: it wipes everything.

## Pull requests

Small and focused, one concern each. CI must pass: lint, tests against Postgres, coverage gate.
