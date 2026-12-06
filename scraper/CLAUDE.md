# scraper/

Python package `shopping_scraper` (run with `python -m shopping_scraper`).

- Each store is a class in `shopping_scraper/stores/` with a `parse_product(html, url)` method.
- Parser tests run on saved pages in `tests/fixtures/`; never fetch live pages in tests.
- `tests/test_db.py` needs `DATABASE_URL` and applies `../db/migrations` itself.
