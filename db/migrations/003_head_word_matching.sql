-- Stricter shopping-list matching: the item's main word must head the product name.
--
-- "pepino" should match "Pepino" and "Mini Pepino", not "Gaspacho com Pepino" or "Iogurte Grego
-- Pepino e Hortelã"; "tomate" should match "Tomate Rama", not "Molho Napolitano de Tomate".
-- Any word of the item can lead ("lombos de salmao" matches "Salmão em Lombos").
-- Brand words, connector words and labels such as "bio" are skipped before judging the head.

-- Words of a normalised product name with brand words, connectors and labels removed.
CREATE OR REPLACE FUNCTION name_head(name_norm text, brand_norm text) RETURNS text[]
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT coalesce(array_agg(w ORDER BY i), ARRAY[]::text[])
    FROM regexp_split_to_table(coalesce(name_norm, ''), '[^a-z0-9]+') WITH ORDINALITY AS t(w, i)
    WHERE w <> ''
      AND NOT w = ANY (ARRAY['de','da','do','das','dos','e','em','com','a','o','os','as','ao','c','p','para',
                             'bio','biologico','biologica','continente','auchan','lidl','pingo','doce','polegar',
                             -- presentation words that come before the product itself
                             'mini','couve','bife','bifes','file','filete','filetes','embalagem','pack','emb'])
      AND NOT w = ANY (regexp_split_to_array(coalesce(brand_norm, ''), '[^a-z0-9]+'))
$$;

-- Like name_matches, but the name's first head word must be one of the matching alternative's words:
-- "Pepino" and "Mini Pepino" match "pepino"; "Gaspacho com Pepino" does not.
CREATE OR REPLACE FUNCTION name_matches_head(name_norm text, brand_norm text, alts jsonb, excl text[])
RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT EXISTS (
               SELECT 1 FROM jsonb_array_elements(alts) a
               WHERE NOT EXISTS (
                         SELECT 1 FROM jsonb_array_elements_text(a) w WHERE name_norm !~ ('\m' || w)
                     )
                 AND EXISTS (
                         SELECT 1 FROM jsonb_array_elements_text(a) w
                         WHERE (name_head(name_norm, brand_norm))[1] LIKE w || '%'
                     )
           )
       AND NOT EXISTS (SELECT 1 FROM unnest(excl) x WHERE name_norm ~ ('\m' || x))
$$;

-- Non-food: also catch books, pets, homeware and party goods by URL or category.
CREATE OR REPLACE FUNCTION is_non_food(url text, category text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT coalesce(url, '') ~ '/(beleza|higiene|limpeza|animais|bebe|casa|bricolage|brinquedos|eletrodomesticos|tecnologia|papelaria|saude|desporto|roupa|jardim|cuidados|livros|livraria|lazer|decoracao|festas|mascotes|pet)[-/]'
        OR norm_text(category) ~ '(beleza|higiene|limpeza|animais|bebe|cosmetica|perfumaria|detergente|cuidado pessoal|livro|livraria|brinquedo|papelaria|decoracao|festa|vela|jogo)'
        OR norm_text(category) ~ '\m(cao|caes|gato|gatos|mascote|mascotes|pet)\M'
$$;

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
              AND name_matches_head(norm_text(p.name), norm_text(p.brand), $2, $3)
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

SELECT refresh_all_item_matches();
