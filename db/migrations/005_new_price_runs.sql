-- Separate the every-10-minutes "price what was just added" runs from the daily full price run.
-- Both used kind 'prices', so a quick run early in the morning made the daily run look done.
ALTER TABLE scrape_runs DROP CONSTRAINT IF EXISTS scrape_runs_kind_check;
ALTER TABLE scrape_runs ADD CONSTRAINT scrape_runs_kind_check CHECK (kind IN ('index', 'prices', 'new_prices'));

-- Past quick runs can't be told apart from daily ones by kind; the daily run refreshes every tracked
-- product, so a run that saved nothing and was stopped by a bot check was never a full daily run.
UPDATE scrape_runs SET kind = 'new_prices'
WHERE kind = 'prices' AND ok_count = 0 AND last_error LIKE 'stopped after%';
