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

// ---------- my items ----------

async function loadItems() {
  const [items, basket] = await Promise.all([api("/items"), api("/basket")]);
  const box = $("#items");
  box.replaceChildren();
  $("#items-empty").hidden = items.length > 0;
  renderBasket(basket);
  for (const c of items) {
    const rows = c.by_store.map((sb, i) =>
      el("tr", { class: i === 0 ? "cheapest" : "" },
        el("td", {}, el("span", { class: `store ${sb.store_id}` }, stores[sb.store_id]?.name || sb.store_id), " ",
          el("a", { href: sb.offer.product.url, target: "_blank", rel: "noopener", class: "muted" }, sb.offer.product.name)),
        el("td", {}, ...priceNodes(sb.offer.product)),
        el("td", {}, c.item.quantity > 1 ? `${c.item.quantity}× = ${eur.format(sb.total)}` : "")));
    const missing = c.item.products.length === 0
      ? el("p", { class: "muted" }, "Sem produtos ligados.")
      : c.by_store.length === 0 ? el("p", { class: "muted" }, "Ainda sem preços. Aparecem depois do próximo scrape diário.") : null;
    box.append(el("div", { class: "item" },
      el("div", { class: "item-head" },
        el("h3", {}, c.item.name),
        el("span", { class: "muted" },
          c.compare_by === "unit_price" ? "comparado por preço/unidade" : "comparado por preço",
          c.savings ? ` · poupa ${eur.format(c.savings)}` : ""),
        el("button", { onclick: () => openItem(c.item.id) }, "Editar / equivalentes")),
      missing,
      rows.length ? el("table", {}, el("tbody", {}, rows)) : null));
  }
}

function renderBasket(b) {
  const box = $("#basket");
  box.replaceChildren();
  if (!b.items) return;
  box.append(el("div", { class: "tile best" }, el("span", { class: "muted" }, "Melhor combinação"), el("b", {}, eur.format(b.best_mix))));
  for (const s of b.stores) {
    box.append(el("div", { class: "tile" },
      el("span", { class: `store ${s.store_id}` }, stores[s.store_id]?.name || s.store_id),
      el("b", {}, eur.format(s.total)),
      s.missing ? el("span", { class: "muted" }, `faltam ${s.missing} de ${b.items}`) : el("span", { class: "muted" }, "cabaz completo")));
  }
}

async function openItem(id) {
  const items = await api("/items");
  const c = items.find((x) => x.item.id === id);
  if (!c) return;
  currentItem = c.item;
  $("#dlg-title").textContent = c.item.name;
  $("#dlg-name").value = c.item.name;
  $("#dlg-pref").value = c.item.preference;
  $("#dlg-qty").value = c.item.quantity;
  $("#dlg-products").replaceChildren(...c.item.products.map((p) =>
    productCard(p, [el("button", { onclick: async () => { await api(`/items/${id}/products/${p.id}`, { method: "DELETE" }); openItem(id); } }, "Remover")])));
  $("#dlg-suggestions").replaceChildren(el("p", { class: "muted" }, "A procurar…"));
  if (!$("#item-dialog").open) $("#item-dialog").showModal();
  const sugg = await api(`/items/${id}/suggestions`);
  $("#dlg-suggestions").replaceChildren(...(sugg.length ? sugg.map((p) =>
    productCard(p, [el("button", { class: "primary", onclick: async () => { await api(`/items/${id}/products`, { method: "POST", body: { product_id: p.id } }); openItem(id); } }, "É equivalente")]))
    : [el("p", { class: "muted" }, "Sem sugestões. Pesquise e adicione manualmente.")]));
}

$("#item-dialog").addEventListener("close", () => { currentItem = null; loadItems(); });
$("#dlg-save").addEventListener("click", async () => {
  if (!currentItem) return;
  await api(`/items/${currentItem.id}`, { method: "PATCH", body: { name: $("#dlg-name").value, preference: $("#dlg-pref").value, quantity: Number($("#dlg-qty").value) } });
  $("#dlg-title").textContent = $("#dlg-name").value;
});
$("#dlg-delete").addEventListener("click", async () => {
  if (!currentItem) return;
  await api(`/items/${currentItem.id}`, { method: "DELETE" });
  $("#item-dialog").close();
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
    const pick = el("select", {}, el("option", { value: "" }, "Adicionar a…"),
      ...items.map((c) => el("option", { value: c.item.id }, c.item.name)));
    pick.addEventListener("change", async () => {
      if (!pick.value) return;
      await api(`/items/${pick.value}/products`, { method: "POST", body: { product_id: p.id } });
      pick.replaceWith(el("span", { class: "muted" }, "adicionado ✓"));
    });
    const add = el("button", { class: "primary", onclick: async () => {
      const created = await api("/items", { method: "POST", body: { name: cleanName(p.name), product_ids: [p.id] } });
      showTab("items");
      openItem(created.item.id);
    } }, "Novo favorito");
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
