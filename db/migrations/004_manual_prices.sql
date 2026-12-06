-- Prices typed in by hand, for stores the scraper can't read (Continente's bot check, stores with no
-- online shop). A manual product belongs to one item and store, is never scraped, and only reaches
-- comparisons through the item's pins (item_products), not through name matching.

ALTER TABLE products ADD COLUMN IF NOT EXISTS manual boolean NOT NULL DEFAULT false;

INSERT INTO stores (id, name, base_url, full_catalogue) VALUES
    ('mercadona',   'Mercadona',   'https://www.mercadona.pt',  false),
    ('intermarche', 'Intermarché', 'https://www.intermarche.pt', false),
    ('leclerc',     'E.Leclerc',   'https://www.e-leclerc.pt',  false)
ON CONFLICT (id) DO NOTHING;

-- Candidate products for an item, best first within each store (at most per_store per store).
-- Pinned products (item_products) are always included; rejected ones (item_exclusions) never.
-- A product only matches when the item's main word heads its name (see name_matches_head).
CREATE OR REPLACE FUNCTION item_candidates(p_item bigint, per_store int DEFAULT 20)
RETURNS TABLE (product_id bigint, store_id text, rank int, pinned boolean)
LANGUAGE plpgsql STABLE AS $fn$
DECLARE
    q      text;
    qn     text;
    phrase text;
    u      text;
    pq     record;
    pats   text[];
BEGIN
    SELECT coalesce(nullif(i.query, ''), i.name), i.unit INTO q, u FROM items i WHERE i.id = p_item;
    IF q IS NULL THEN
        RETURN;
    END IF;
    SELECT * INTO pq FROM parse_item_query(q);
    qn := norm_text(q);
    phrase := array_to_string(ARRAY(SELECT jsonb_array_elements_text(pq.alts -> 0)), ' ');
    -- one LIKE pattern per alternative (its first word), so the trigram index can narrow the scan
    pats := ARRAY(SELECT '%' || (a ->> 0) || '%' FROM jsonb_array_elements(pq.alts) a);

    RETURN QUERY EXECUTE $q$
        WITH matched AS (
            SELECT p.id, p.store_id, false AS pinned, norm_text(p.name) AS n
            FROM products p
            WHERE cardinality($1) > 0
              AND norm_text(p.name) LIKE ANY ($1)
              AND p.active
              AND NOT p.manual
              AND name_matches_head(norm_text(p.name), norm_text(p.brand), $2, $3)
              AND NOT is_non_food(p.url, p.category)
              AND ($4::text IS NULL OR p.unit IS NULL OR p.unit = $4)
              AND NOT EXISTS (SELECT 1 FROM item_exclusions x WHERE x.item_id = $5 AND x.product_id = p.id)
            UNION ALL
            SELECT p.id, p.store_id, true, norm_text(p.name)
            FROM item_products ip JOIN products p ON p.id = ip.product_id
            WHERE ip.item_id = $5 AND p.active
        ),
        dedup AS (SELECT DISTINCT ON (id) * FROM matched ORDER BY id, pinned DESC),
        ranked AS (
            SELECT d.id, d.store_id, d.pinned,
                   row_number() OVER (
                       PARTITION BY d.store_id
                       ORDER BY d.pinned DESC, (d.n LIKE $6 || '%') DESC,
                                similarity(d.n, $7) DESC, length(d.n), d.id
                   )::int AS rk
            FROM dedup d
        )
        SELECT id, store_id, rk, pinned FROM ranked WHERE rk <= $8 OR pinned ORDER BY store_id, rk
    $q$ USING pats, pq.alts, pq.excl, u, p_item, phrase, qn, per_store;
END $fn$;

SELECT refresh_all_item_matches();
