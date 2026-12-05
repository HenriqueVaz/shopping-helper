// Shopping Helper web UI: plain JS, no build step. Talks to the Go API under /api.

const $ = (sel, root = document) => root.querySelector(sel);
const eur = new Intl.NumberFormat("pt-PT", { style: "currency", currency: "EUR" });
const UNIT = { kg: "kg", l: "L", un: "un" };
let stores = {};
let currentItem = null;

async function api(path, opts = {}) {
  const res = await fetch(`/api${path}`, {
    headers: { "Content-Type": "application/json" },
    ...opts,
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null) e.setAttribute(k, v);
  }
  for (const c of children.flat()) if (c !== null && c !== undefined) e.append(c);
  return e;
}

function priceNodes(p) {
  const l = p.latest;
  if (!l) return [el("span", { class: "muted" }, "sem preço ainda (atualiza no próximo scrape diário)")];
  if (!l.available || l.price == null) return [el("span", { class: "muted" }, "indisponível")];
  const out = [el("span", { class: "price" }, eur.format(l.price))];
  if (p.manual) out.push(el("span", { class: "badge manual", title: "Preço inserido à mão" }, `à mão · ${new Date(l.scraped_at).toLocaleDateString("pt-PT")}`));
  if (l.regular_price) out.push(el("span", { class: "was" }, eur.format(l.regular_price)));
  if (l.on_promo) out.push(el("span", { class: "badge" }, l.promo_label || "promo"));
  if (l.unit_price && l.unit) out.push(el("span", { class: "unit" }, `${eur.format(l.unit_price)}/${UNIT[l.unit]}`));
  if (l.promo_ends) out.push(el("div", { class: "muted" }, `até ${new Date(l.promo_ends).toLocaleDateString("pt-PT")}`));
  return out;
}

function productCard(p, actions = []) {
  const node = $("#product-card").content.firstElementChild.cloneNode(true);
  const img = $("img", node);
  if (p.image_url) img.src = p.image_url; else img.remove();
  const s = $(".store", node);
  s.textContent = stores[p.store_id]?.name || p.store_id;
  s.classList.add(p.store_id);
  const a = $(".name", node);
  a.textContent = p.name;
  a.href = p.url;
  $(".price-line", node).append(...priceNodes(p));
  if (p.matched_by === "barcode") $(".price-line", node).append(el("div", { class: "muted" }, "mesmo código de barras"));
  $(".actions", node).append(...actions);
  return node;
}

// ---------- tabs ----------

function showTab(name) {
  document.querySelectorAll("nav button").forEach((b) => b.classList.toggle("active", b.dataset.tab === name));
  document.querySelectorAll("main > section").forEach((s) => (s.hidden = s.id !== `tab-${name}`));
  if (name === "items") loadItems();
  if (name === "promos") loadPromos();
  history.replaceState(null, "", `#${name}`);
}

// ---------- shopping list ----------

const amount = (q, unit) => unit === "un" ? `${Math.round(q * 10) / 10} un`
  : q < 1 ? `${Math.round(q * 1000)} ${unit === "kg" ? "g" : "ml"}` : `${Math.round(q * 100) / 100} ${UNIT[unit]}`;
const storeName = (id) => stores[id]?.name || id;
const storeTag = (id) => el("span", { class: `store ${id}` }, storeName(id));
const compareText = (o) => o.compare_by === "unit_price"
  ? `${eur.format(o.compare)}/${UNIT[o.product.latest.unit]}` : eur.format(o.compare);

async function exclude(itemId, productId, reopen = false) {
  await api(`/items/${itemId}/exclusions`, { method: "POST", body: { product_id: productId } });
  if (reopen) openItem(itemId); else loadItems();
}

function offerLine(o, itemId) {
  const p = o.product;
  return el("div", {},
    el("a", { href: p.url, target: "_blank", rel: "noopener" }, p.name), " ",
    el("span", { class: "muted" }, `${eur.format(p.latest.price)} · ${compareText(o)}`),
    p.latest.on_promo ? el("span", { class: "badge" }, p.latest.promo_label || "promo") : null,
    el("button", { class: "x", title: "Não é isto: excluir este produto", onclick: () => exclude(itemId, p.id) }, "✕"));
}

async function loadItems() {
  const [items, basket] = await Promise.all([api("/items"), api("/basket")]);
  const box = $("#items");
  box.replaceChildren();
  $("#items-empty").hidden = items.length > 0;
  renderBasket(basket);
  for (const c of items) {
    const it = c.item;
    const rows = c.by_store.map((sb, i) => {
      const p = sb.offer.product;
      return el("tr", { class: i === 0 ? "cheapest" : "" },
        el("td", {}, storeTag(sb.store_id), " ",
          el("a", { href: p.url, target: "_blank", rel: "noopener" }, p.name),
          el("button", { class: "x", title: "Não é isto: excluir este produto", onclick: () => exclude(it.id, p.id) }, "✕"),
          sb.alternatives.length ? el("details", { class: "alts" },
            el("summary", {}, `mais ${sb.matches - 1} opç${sb.matches - 1 === 1 ? "ão" : "ões"}`),
            ...sb.alternatives.map((o) => offerLine(o, it.id))) : null),
        el("td", {}, ...priceNodes(p)),
        el("td", { class: "muted" }, c.ref_amount
          ? `${eur.format(sb.total)} por ${amount(c.ref_amount * it.quantity, c.unit)}`
          : it.quantity > 1 ? `${it.quantity}× = ${eur.format(sb.total)}` : ""));
    });
    const notes = [];
    if (!it.products.length) notes.push("Nenhum produto encontrado. Experimente outros termos de pesquisa (ex.: outra grafia).");
    else if (!rows.length) notes.push("A obter preços… aparecem dentro de ~10 minutos.");
    else if (c.unpriced) notes.push(`${c.unpriced} produto(s) ainda sem preço.`);
    box.append(el("div", { class: "item" },
      el("div", { class: "item-head" },
        el("h3", {}, it.name),
        el("span", { class: "muted" },
          it.query ? `pesquisa: ${it.query} · ` : "",
          !rows.length ? "" : c.compare_by === "unit_price" ? `comparado em €/${UNIT[c.unit]}` : "comparado por preço",
          c.savings_pct ? ` · até ${c.savings_pct}% mais barato` : ""),
        el("button", { onclick: () => openManual(it) }, "+ Preço à mão"),
        el("button", { onclick: () => openItem(it.id) }, "Ajustar")),
      ...notes.map((n) => el("p", { class: "muted" }, n)),
      rows.length ? el("table", {}, el("tbody", {}, rows)) : null));
  }
}

function renderBasket(b) {
  const box = $("#basket");
  box.replaceChildren();
  if (!b.items || !b.stores.length) return;
  box.append(el("div", { class: "tile best" }, el("span", { class: "muted" }, "Melhor combinação"),
    el("b", {}, eur.format(b.best_mix)), el("span", { class: "muted" }, "o mais barato de cada item")));
  for (const s of b.stores) {
    box.append(el("div", { class: "tile" },
      storeTag(s.store_id),
      el("b", {}, `${s.cheapest} de ${b.items}`),
      el("span", { class: "muted" }, "mais baratos aqui"),
      el("span", { class: "muted" }, s.missing ? `${eur.format(s.total)} · faltam ${s.missing}` : `${eur.format(s.total)} · tem tudo`)));
  }
}

async function openItem(id) {
  const items = await api("/items");
  const c = items.find((x) => x.item.id === id);
  if (!c) return;
  const it = (currentItem = c.item);
  $("#dlg-title").textContent = it.name;
  $("#dlg-name").value = it.name;
  $("#dlg-query").value = it.query || "";
  $("#dlg-unit").value = it.unit || "";
  $("#dlg-qty").value = it.quantity;
  $("#dlg-reset").hidden = !it.excluded;
  $("#dlg-reset").textContent = `Repor excluídos (${it.excluded})`;
  const groups = {};
  for (const p of it.products) (groups[p.store_id] ||= []).push(p);
  const box = $("#dlg-products");
  box.replaceChildren();
  if (!it.products.length) box.append(el("p", { class: "muted" }, "Nenhum produto encontrado com estes termos."));
  for (const [sid, ps] of Object.entries(groups)) {
    box.append(el("div", { class: "store-group" }, el("h4", {}, storeTag(sid), el("span", { class: "muted" }, ` ${ps.length}`)),
      ...ps.map((p) => el("div", { class: "row" },
        el("span", {}, el("a", { href: p.url, target: "_blank", rel: "noopener" }, p.name), p.pinned ? el("span", { class: "muted" }, " · fixado") : null),
        el("span", {}, ...priceNodes(p),
          el("button", { class: "x", title: "Não é isto", onclick: () => exclude(id, p.id, true) }, "✕"))))));
  }
  if (!$("#item-dialog").open) $("#item-dialog").showModal();
}

$("#item-dialog").addEventListener("close", () => { currentItem = null; loadItems(); });
$("#dlg-save").addEventListener("click", async () => {
  if (!currentItem) return;
  await api(`/items/${currentItem.id}`, { method: "PATCH", body: {
    name: $("#dlg-name").value, query: $("#dlg-query").value, unit: $("#dlg-unit").value, quantity: Number($("#dlg-qty").value) } });
  openItem(currentItem.id);
});
$("#dlg-reset").addEventListener("click", async () => {
  if (!currentItem) return;
  await api(`/items/${currentItem.id}/exclusions`, { method: "DELETE" });
  openItem(currentItem.id);
});
$("#dlg-delete").addEventListener("click", async () => {
  if (!currentItem) return;
  await api(`/items/${currentItem.id}`, { method: "DELETE" });
  $("#item-dialog").close();
});
$("#add-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const text = $("#add-text").value.trim();
  if (!text) return;
  await api("/items/bulk", { method: "POST", body: { text } });
  $("#add-text").value = "";
  loadItems();
});

// ---------- manual prices ----------

let manualItem = null;

function openManual(it) {
  manualItem = it;
  $("#man-title").textContent = `Preço visto na loja: ${it.name}`;
  $("#man-store").replaceChildren(...Object.values(stores).map((s) => el("option", { value: s.id }, s.name)));
  if (stores.continente) $("#man-store").value = "continente"; // the store we can't read automatically
  $("#man-name").value = "";
  $("#man-name").placeholder = it.name;
  $("#man-price").value = "";
  $("#man-size").value = "";
  $("#man-mode").value = it.unit && it.unit !== "un" ? it.unit : "pack";
  syncManualMode();
  $("#manual-dialog").showModal();
}

function syncManualMode() {
  $("#man-size-wrap").hidden = $("#man-mode").value !== "pack";
}
$("#man-mode").addEventListener("change", syncManualMode);

$("#man-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  if (!manualItem) return;
  const body = { store_id: $("#man-store").value, name: $("#man-name").value.trim(), price: Number($("#man-price").value) };
  const mode = $("#man-mode").value;
  if (mode !== "pack") {
    Object.assign(body, { unit: mode, per_unit: true });
  } else if ($("#man-size").value) {
    const size = Number($("#man-size").value);
    const u = $("#man-size-unit").value;
    const conv = { g: [size / 1000, "kg"], kg: [size, "kg"], ml: [size / 1000, "l"], l: [size, "l"], un: [size, "un"] }[u];
    Object.assign(body, { quantity: conv[0], unit: conv[1] });
  }
  await api(`/items/${manualItem.id}/manual-prices`, { method: "POST", body });
  $("#manual-dialog").close();
  manualItem = null;
  loadItems();
});

// ---------- search & add ----------

async function search(ev) {
  ev?.preventDefault();
  const q = $("#search-q").value.trim();
  if (!q) return;
  const params = new URLSearchParams({ q, limit: 60 });
  if ($("#search-store").value) params.set("store", $("#search-store").value);
  const [results, items] = await Promise.all([api(`/products?${params}`), api("/items")]);
  const box = $("#results");
  if (!results.length) { box.replaceChildren(el("p", { class: "empty" }, "Nada encontrado.")); return; }
  box.replaceChildren(...results.map((p) => {
    const pick = el("select", {}, el("option", { value: "" }, "Fixar no item…"),
      ...items.map((c) => el("option", { value: c.item.id }, c.item.name)));
    pick.addEventListener("change", async () => {
      if (!pick.value) return;
      await api(`/items/${pick.value}/products`, { method: "POST", body: { product_id: p.id } });
      pick.replaceWith(el("span", { class: "muted" }, "fixado ✓"));
    });
    const add = el("button", { class: "primary", onclick: async () => {
      const created = await api("/items", { method: "POST", body: { name: cleanName(p.name), product_ids: [p.id] } });
      showTab("items");
      openItem(created.item.id);
    } }, "Novo item só com este");
    return productCard(p, items.length ? [add, pick] : [add]);
  }));
}

function cleanName(n) {
  return n.length > 60 ? n.slice(0, 60) : n;
}

// ---------- promotions ----------

async function loadPromos() {
  const scope = document.querySelector('input[name="promo-scope"]:checked').value === "all" ? "all" : "favourites";
  const params = new URLSearchParams({ scope });
  if ($("#promo-store").value) params.set("store", $("#promo-store").value);
  const promos = await api(`/promotions?${params}`);
  $("#promos").replaceChildren(...(promos.length ? promos.map((p) => productCard(p))
    : [el("p", { class: "empty" }, scope === "all" ? "Sem promoções registadas." : "Nenhum dos seus produtos está em promoção.")]));
}

// ---------- boot ----------

async function boot() {
  const list = await api("/stores");
  stores = Object.fromEntries(list.map((s) => [s.id, s]));
  for (const sel of [$("#search-store"), $("#promo-store")]) {
    sel.append(...list.map((s) => el("option", { value: s.id }, s.name + (s.full_catalogue ? "" : " (só promoções)"))));
  }
  document.querySelectorAll("nav button").forEach((b) => b.addEventListener("click", () => showTab(b.dataset.tab)));
  $("#search-form").addEventListener("submit", search);
  document.querySelectorAll('input[name="promo-scope"]').forEach((r) => r.addEventListener("change", loadPromos));
  $("#promo-store").addEventListener("change", loadPromos);
  showTab(location.hash.slice(1) || "items");

  const h = await api("/health").catch(() => null);
  const badge = $("#health");
  if (h) {
    const last = h.runs.filter((r) => r.kind === "prices").map((r) => r.started_at).sort().pop();
    badge.textContent = last ? `Preços de ${new Date(last).toLocaleString("pt-PT")}` : "Ainda sem scrapes";
    badge.classList.toggle("bad", !h.scrapers_healthy);
    if (!h.scrapers_healthy) badge.textContent += " · algum scraper falhou";
  }
}

boot().catch((e) => { document.body.prepend(el("p", { class: "empty" }, `Erro: ${e.message}`)); });
