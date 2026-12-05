-- Demo data for trying the UI locally without running the scrapers.
-- psql "$DATABASE_URL" -f db/seed_demo.sql   (wipes products, prices and items!)
TRUNCATE products, prices, items, item_products, scrape_runs RESTART IDENTITY CASCADE;

INSERT INTO products (store_id, store_sku, url, name, brand, ean, quantity, unit, category) VALUES
 ('continente', '2210946', 'https://www.continente.pt/', 'Leite UHT Meio Gordo Mimosa', 'Mimosa', '5601312000013', 1, 'l', 'Leites'),
 ('auchan',     '60151',   'https://www.auchan.pt/',     'Leite Mimosa Meio Gordo 1L', 'MIMOSA', '5601312000013', 1, 'l', NULL),
 ('pingodoce',  '41820',   'https://www.pingodoce.pt/',  'Leite Meio Gordo Mimosa', 'Mimosa', NULL, 1, 'l', 'Leite'),
 ('pingodoce',  '22',      'https://www.pingodoce.pt/',  'Leite Meio Gordo Pingo Doce', 'Pingo Doce', NULL, 1, 'l', 'Leite'),
 ('continente', '8912985', 'https://www.continente.pt/produto/leite-meio-gordo-acores-com-tampa-rosca-continente-8912985.html', 'Leite Meio Gordo Açores com Tampa Rosca Continente', 'Continente', '5601312519119', 1, 'l', 'Leites'),
 ('lidl',       '11511675','https://www.lidl.pt/p/gallo-azeite-subtil/p11511675', 'GALLO Azeite Subtil', 'GALLO', '5601252106615', 0.75, 'l', NULL),
 ('continente', '2076479', 'https://www.continente.pt/', 'Azeite Virgem Extra Subtil Gallo', 'Gallo', '5601252106615', 0.75, 'l', 'Azeites'),
 ('auchan',     '2479',    'https://www.auchan.pt/pt/alimentacao/mercearia/bolachas-e-bolos/bolos-recheados/bolacha-cuetara-waffer-fresh-coco-150g/2479.html', 'Bolacha Cuétara Waffer Fresh Côco 150g', 'CUÉTARA', '8434165442863', 0.15, 'kg', NULL),
 ('pingodoce',  '975852',  'https://www.pingodoce.pt/home/produtos/aguas-sumos-e-refrigerantes/aguas/aguas-com-gas/agua-com-gas-limao-pack-8-frize-975852.html', 'Água com Gás Limão Pack 8', 'Frize', NULL, 2, 'l', 'Águas com Gás');

INSERT INTO prices (product_id, scraped_at, price, regular_price, unit_price, unit, on_promo, promo_label, promo_ends) VALUES
 (1, now() - interval '2 days', 0.99, NULL, 0.99, 'l', false, NULL, NULL),
 (1, now(), 0.95, NULL, 0.95, 'l', false, NULL, NULL),
 (2, now(), 0.89, 1.05, 0.89, 'l', true, '-15%', current_date + 4),
 (3, now(), 0.97, NULL, 0.97, 'l', false, NULL, NULL),
 (4, now(), 0.79, NULL, 0.79, 'l', false, NULL, NULL),
 (5, now(), 0.87, NULL, 0.87, 'l', false, NULL, NULL),
 (6, now(), 3.79, 7.99, 5.05, 'l', true, '-52%', NULL),
 (7, now(), 6.49, NULL, 8.65, 'l', false, NULL, NULL),
 (8, now(), 0.99, 1.69, 6.6, 'kg', true, '-41%', current_date + 1),
 (9, now(), 4.35, 5.98, 2.17, 'l', true, '-27%', NULL);

INSERT INTO items (user_id, name, preference, quantity) VALUES
 (1, 'Leite meio-gordo 1L', 'usual', 6),
 (1, 'Azeite Gallo Subtil 750ml', 'preferred', 1);
INSERT INTO item_products (item_id, product_id) VALUES (1, 1), (1, 2), (1, 3), (1, 4), (2, 6), (2, 7);

INSERT INTO scrape_runs (store_id, kind, finished_at, ok_count, error_count) VALUES
 ('continente', 'prices', now(), 3, 0), ('pingodoce', 'prices', now(), 3, 0),
 ('auchan', 'prices', now(), 2, 0), ('lidl', 'prices', now(), 1, 0);
SELECT refresh_all_item_matches();
