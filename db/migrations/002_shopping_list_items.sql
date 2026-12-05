-- Shopping-list items: a favourite is a generic search ("peito de frango"), matched automatically
-- against every store's catalogue, instead of hand-picked products.
--
-- Query syntax (items.query, defaults to items.name):
--   words in one alternative must all appear (accent-insensitive, at the start of a word):  "queijo feta"
--   alternatives are separated by "," or "|":                                              "brocolos, broculos"
--   a leading "-" excludes products containing that word:                                  "tomate -polpa -molho"
--   short connector words (de, da, do, e, em, para...) are ignored; plural "s" is optional.

ALTER TABLE items ADD COLUMN IF NOT EXISTS query text;
ALTER TABLE items ADD COLUMN IF NOT EXISTS unit text CHECK (unit IN ('kg', 'l', 'un'));

-- Products the user rejected for an item ("not this one").
CREATE TABLE IF NOT EXISTS item_exclusions (
    item_id     bigint NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    product_id  bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    PRIMARY KEY (item_id, product_id)
);

-- Normalise one search word: unaccent, lowercase, keep letters/digits, drop a plural "s".
CREATE OR REPLACE FUNCTION norm_word(w text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN length(x) >= 5 AND x LIKE '%s' THEN left(x, -1) ELSE x END
    FROM (SELECT regexp_replace(norm_text(w), '[^a-z0-9]', '', 'g') AS x) s
$$;

-- Parse an item query into alternatives (jsonb array of word arrays) and excluded words.
CREATE OR REPLACE FUNCTION parse_item_query(q text, OUT alts jsonb, OUT excl text[])
LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    part text;
    tok  text;
    words text[];
    stop constant text[] := ARRAY['de','da','do','das','dos','e','em','para','a','o','os','as','ao','c','p'];
BEGIN
    alts := '[]'::jsonb;
    excl := ARRAY[]::text[];
    FOREACH part IN ARRAY regexp_split_to_array(coalesce(q, ''), '[,|]') LOOP
        words := ARRAY[]::text[];
        FOREACH tok IN ARRAY regexp_split_to_array(trim(part), '\s+') LOOP
            CONTINUE WHEN tok = '';
            IF left(tok, 1) = '-' THEN
                IF norm_word(substr(tok, 2)) <> '' THEN
                    excl := excl || norm_word(substr(tok, 2));
                END IF;
            ELSIF norm_word(tok) <> '' AND NOT norm_word(tok) = ANY(stop) THEN
                words := words || norm_word(tok);
            END IF;
        END LOOP;
        IF cardinality(words) > 0 THEN
            alts := alts || jsonb_build_array(to_jsonb(words));
        END IF;
    END LOOP;
END $$;

-- True for products outside groceries (cosmetics, cleaning, pets, home...), judged from URL path and category.
CREATE OR REPLACE FUNCTION is_non_food(url text, category text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT coalesce(url, '') ~ '/(beleza|higiene|limpeza|animais|bebe|casa|bricolage|brinquedos|eletrodomesticos|tecnologia|papelaria|saude|desporto|roupa|jardim|cuidados)[-/]'
        OR norm_text(category) ~ '(beleza|higiene|limpeza|animais|bebe|cosmetica|perfumaria|detergente|cuidado pessoal|livro|brinquedo|papelaria)' OR norm_text(category) ~ '\m(cao|caes|gato|gatos)\M'
$$;

-- Does a normalised product name satisfy the parsed query?
CREATE OR REPLACE FUNCTION name_matches(name_norm text, alts jsonb, excl text[]) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT EXISTS (
               SELECT 1 FROM jsonb_array_elements(alts) a
               WHERE NOT EXISTS (
                   SELECT 1 FROM jsonb_array_elements_text(a) w WHERE name_norm !~ ('\m' || w)
               )
           )
       AND NOT EXISTS (SELECT 1 FROM unnest(excl) x WHERE name_norm ~ ('\m' || x))
$$;

-- Candidate products for an item, best first within each store (at most per_store per store).
-- Pinned products (item_products) are always included; rejected ones (item_exclusions) never.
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
              AND name_matches(norm_text(p.name), $2, $3)
              AND NOT is_non_food(p.url, p.category)
              AND ($4::text IS NULL OR p.unit IS NULL OR p.unit = $4)
              AND NOT EXISTS (SELECT 1 FROM item_exclusions x WHERE x.item_id = $5 AND x.product_id = p.id)
            UNION ALL
            SELECT p.id, p.store_id, true, norm_text(p.name)
            FROM item_products ip JOIN products p ON p.id = ip.product_id
            WHERE ip.item_id = $5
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

-- Matching scans the whole catalogue, so results are cached per item.
-- Refreshed by the API when an item changes and by the scraper after each catalogue index.
CREATE TABLE IF NOT EXISTS item_matches (
    item_id     bigint NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    product_id  bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    store_id    text NOT NULL,
    rank        int NOT NULL,
    pinned      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (item_id, product_id)
);
CREATE INDEX IF NOT EXISTS item_matches_product_idx ON item_matches (product_id);

CREATE OR REPLACE FUNCTION refresh_item_matches(p_item bigint) RETURNS int
LANGUAGE plpgsql AS $$
DECLARE n int;
BEGIN
    DELETE FROM item_matches WHERE item_id = p_item;
    INSERT INTO item_matches (item_id, product_id, store_id, rank, pinned)
    SELECT p_item, c.product_id, c.store_id, c.rank, c.pinned FROM item_candidates(p_item) c;
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;

CREATE OR REPLACE FUNCTION refresh_all_item_matches() RETURNS int
LANGUAGE plpgsql AS $$
DECLARE total int := 0; r record;
BEGIN
    FOR r IN SELECT id FROM items LOOP
        total := total + refresh_item_matches(r.id);
    END LOOP;
    RETURN total;
END $$;
