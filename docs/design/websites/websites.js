"use strict";
/* Websites workspace concept. Illustrative content for a fictional game-hosting site, simulated operations. */
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (v) => String(v ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const clone = (v) => JSON.parse(JSON.stringify(v));
// Artwork is drawn locally as placeholders, so the concept needs no network.
const artOf = (file) => {
  const name = String(file).replace(/\.[a-z]+$/i, "").replace(/featured$/, "");
  const hue = [...name].reduce((h, ch) => (h * 31 + ch.charCodeAt(0)) % 360, 7);
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 180"><rect width="320" height="180" fill="hsl(${hue} 45% 22%)"/><text x="160" y="98" fill="hsl(${hue} 80% 75%)" font-family="sans-serif" font-size="20" text-anchor="middle">${name.slice(0, 24)}</text></svg>`;
  return "data:image/svg+xml," + encodeURIComponent(svg);
};
const reduceMotion = matchMedia("(prefers-reduced-motion: reduce)").matches;

/* Icons: one 24px grid, 1.75 stroke, drawn paths. */
const PATHS = {
  globe: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18Z M3 12h18 M12 3c2.5 2.7 3.8 5.7 3.8 9s-1.3 6.3-3.8 9c-2.5-2.7-3.8-5.7-3.8-9S9.5 5.7 12 3Z",
  grid: "M4 4h7v7H4z M13 4h7v7h-7z M4 13h7v7H4z M13 13h7v7h-7z",
  server: "M4 4h16v6H4z M4 14h16v6H4z M8 7h.01 M8 17h.01",
  flow: "M5 4h5v5H5z M14 15h5v5h-5z M7.5 9v3.5a3 3 0 0 0 3 3H14",
  history: "M3 12a9 9 0 1 0 2.6-6.4L3 8 M3 3v5h5 M12 7v5l3 2",
  shield: "M12 3 4 6v6c0 4.5 3.4 8 8 9 4.6-1 8-4.5 8-9V6z M9 12l2 2 4-4",
  plug: "M9 3v5 M15 3v5 M6 8h12v3a6 6 0 0 1-12 0z M12 17v4",
  editor: "M3 5h18v14H3z M12 5v14 M6 9h3 M15 9h3 M6 13h2 M15 13h2",
  list: "M8 6h13 M8 12h13 M8 18h13 M3.5 6h.01 M3.5 12h.01 M3.5 18h.01",
  image: "M4 4h16v16H4z M4 16l5-5 4 4 2-2 5 5 M15 8.5h.01",
  commit: "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8Z M3 12h5 M16 12h5",
  release: "M12 3v12 M7 10l5 5 5-5 M4 21h16",
  report: "M6 3h9l4 4v14H6z M14 3v5h5 M9 13l2 2 4-4",
  link: "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1 M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1",
  search: "M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14Z M20 20l-4-4",
  bell: "M6 16V11a6 6 0 0 1 12 0v5l2 2H4z M10 20a2 2 0 0 0 4 0",
  chevron: "M7 10l5 5 5-5",
  check: "M5 12.5l4.5 4.5L19 7",
  alert: "M12 4 2.5 20h19z M12 10v4 M12 17h.01",
  x: "M6 6l12 12 M18 6 6 18",
  menu: "M4 7h16 M4 12h16 M4 17h16",
  monitor: "M3 4h18v12H3z M8 20h8 M12 16v4",
  phone: "M8 2h8v20H8z M11 18h2",
  upload: "M12 16V4 M7 9l5-5 5 5 M4 20h16",
  arrow: "M5 12h14 M13 6l6 6-6 6",
  undo: "M9 14 4 9l5-5 M4 9h10a6 6 0 0 1 0 12h-3",
  code: "M8 8l-4 4 4 4 M16 8l4 4-4 4 M13.5 5l-3 14",
  lock: "M6 11h12v9H6z M8.5 11V8a3.5 3.5 0 0 1 7 0v3",
  eye: "M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6Z",
  sync: "M4 9a8 8 0 0 1 14-3l2 2 M20 4v4h-4 M20 15a8 8 0 0 1-14 3l-2-2 M4 20v-4h4",
  sparkle: "M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z M19 16l.8 2.2L22 19l-2.2.8L19 22l-.8-2.2L16 19l2.2-.8z",
};
const icon = (n, cls = "") => `<svg class="ic ${cls}" viewBox="0 0 24 24" aria-hidden="true"><path d="${PATHS[n]}"/></svg>`;

/* Example Hosting content model after extraction. */
const LADDER = [[2, 5.99], [4, 11.99], [6, 17.99], [8, 23.99], [10, 29.99], [12, 35.99], [16, 47.99], [20, 59.99], [24, 71.99], [28, 83.99], [32, 95.99], [48, 143.99]];
const TIERS = { light: { label: "Light", min: 2 }, medium: { label: "Medium", min: 4 }, heavy: { label: "Heavy", min: 8 }, extra: { label: "Extra heavy", min: 12 } };
const money = (n) => "$" + Number(n).toFixed(2);

const games = {};
for (const g of window.SAMPLE_GAMES) games[g.id] = { ...g, override: null, imageFile: null };
games["ark-evolved"].override = { value: 17.99, where: "Home spotlight and Popular Games" };

const published = {
  games,
  ladder: Object.fromEntries(LADDER),
  featured: { game: "hytale", title: "Hytale", blurb: "Get ready for the next generation of block-based adventure. Host your Hytale server with Example Hosting.", override: { value: 23.99, where: "Home featured banner" } },
  spotlight: [
    { id: "minecraft-java", label: "POPULAR", blurb: "The world's #1 survival sandbox. Build, mine, and explore." },
    { id: "palworld", label: "POPULAR", blurb: "Build bases, catch and battle Pals in an open-world survival adventure." },
    { id: "ark-evolved", label: "POPULAR", blurb: "Tame dinosaurs, build bases, and survive in a prehistoric open world." },
    { id: "dayz", label: "POPULAR", blurb: "Post-apocalyptic survival. Scavenge, craft, and outlast the undead." },
    { id: "7-days-to-die", label: "POPULAR", blurb: "Tower defense meets zombie survival. Every 7 days, the horde comes." },
  ],
  popular: ["minecraft-java", "ark-evolved", "palworld", "terraria", "satisfactory", "7-days-to-die", "garrys-mod", "dayz"],
  perks: [
    ["Instant Deployment", "Server goes live in seconds. No waiting, no hassle. Game on immediately."],
    ["DDoS Protection", "Enterprise-grade security keeps your server safe and online."],
    ["Fair Pricing", "Premium performance without breaking the bank."],
    ["99.9% Uptime", "Rock-solid infrastructure keeps your game running around the clock."],
    ["Battery Backup", "UPS systems at our datacenters ensure continuous power during outages."],
    ["24/7 Support", "Real human support whenever you need help. Always here for you."],
  ].map(([title, desc]) => ({ title, desc })),
  faq: [
    ["How fast is server deployment?", "Server deployment is fully automated and instant! Within a few minutes of purchase, your server will be live and ready to play. You'll receive an email with complete details on how to connect, access your control panel, and get started with your new server."],
    ["What payment methods do you accept?", "We accept all major credit cards, PayPal, and cryptocurrency. All payments are processed securely through our payment gateway."],
    ["Can I install custom mods?", "Absolutely! You have full FTP access to upload any mods, plugins, or custom configurations you want. We also support Steam Workshop integration."],
    ["Do you offer refunds?", "We offer a 7-day money-back guarantee on all plans. No questions asked - just contact support for a full refund."],
  ].map(([q, a]) => ({ q, a })),
  about: { story: "", team: ["Placeholder", "Placeholder"] },
};

const state = {
  view: "editor",
  role: "admin",
  page: "home",
  tab: "content",
  viewport: "desktop",
  pane: "draft",
  sync: true,
  sel: null,
  zoom: "fit",
  prevChg: new Set(),
  live: clone(published),
  draft: clone(published),
  liveSha: "a41c7e2",
  publish: { stage: "draft", step: -1, times: [], log: [], prev: "", failed: false, requestedBy: null, failNext: false, sha: null, message: "" },
  releases: [
    { sha: "a41c7e2", msg: "Move site content into content files", by: "Kyle · approved extraction", when: "11 Oct 2026, 16:20", note: "WeManageIt content extraction (merge request !1)" },
    { sha: "84bbc79", msg: "games page visuals", by: "GitLab CI", when: "29 Sep 2026, 22:47", note: "Predates content files. The editor cannot map this release.", premap: true },
  ],
  assetSel: "arkevolved.png",
  contentTab: "games",
  gameQuery: "",
  gameTier: "all",
  assetQuery: "",
};

/* Pricing */
const tierPrice = (c, g) => c.ladder[TIERS[g.tier].min];
const cardPrice = (c, id) => (c.games[id].override ? c.games[id].override.value : tierPrice(c, c.games[id]));
const featuredPrice = (c) => (c.featured.override ? c.featured.override.value : tierPrice(c, c.games[c.featured.game]));
const art = (c, g) => g.imageFile || artOf(g.image);

/* Change detection: field-level diff, each change names its file and pages. */
function changes() {
  const a = state.live, b = state.draft, out = [];
  const add = (key, bind, file, label, from, to, pages) => out.push({ key, bind, file, label, from, to, pages });
  for (const id of Object.keys(b.games)) {
    const x = a.games[id], y = b.games[id], where = pagesFor(id);
    if (x.name !== y.name) add(id + ".name", "game:" + id, "content/games.json", `${y.name} · name`, x.name, y.name, where);
    if (x.desc !== y.desc) add(id + ".desc", "game:" + id, "content/games.json", `${y.name} · description`, x.desc, y.desc, where);
    if (x.category !== y.category) add(id + ".cat", "game:" + id, "content/games.json", `${y.name} · category`, x.category, y.category, where);
    if (x.tier !== y.tier) add(id + ".tier", "game:" + id, "content/games.json", `${y.name} · tier`, `${TIERS[x.tier].label} · from ${money(tierPrice(a, x))}`, `${TIERS[y.tier].label} · from ${money(tierPrice(b, y))}`, where);
    if (JSON.stringify(x.override) !== JSON.stringify(y.override)) add(id + ".ovr", "game:" + id, "content/games.json", `${y.name} · Home price`, x.override ? `${money(x.override.value)} (override)` : "Tier price", y.override ? `${money(y.override.value)} (override)` : `Tier price · ${money(tierPrice(b, y))}`, where);
    if (x.imageFile !== y.imageFile) add(id + ".img", "game:" + id, "public/images/games/" + y.image, `${y.name} · image`, y.image, y.imageName || "new image", where);
  }
  for (const gb of Object.keys(b.ladder)) if (a.ladder[gb] !== b.ladder[gb]) {
    const n = Object.values(b.games).filter((g) => TIERS[g.tier].min === +gb).length;
    add("ladder." + gb, "ladder", "content/pricing.json", `Price ladder · ${gb} GB`, money(a.ladder[gb]), money(b.ladder[gb]), [`Starting price for ${n} games`, "Every plan page"]);
  }
  const fa = a.featured, fb = b.featured;
  if (fa.game !== fb.game) add("featured.game", "featured", "content/pages/home.json", "Featured game", a.games[fa.game].name, b.games[fb.game].name, ["Home"]);
  if (fa.title !== fb.title) add("featured.title", "featured", "content/pages/home.json", "Featured banner · title", fa.title, fb.title, ["Home"]);
  if (fa.blurb !== fb.blurb) add("featured.blurb", "featured", "content/pages/home.json", "Featured banner · text", fa.blurb, fb.blurb, ["Home"]);
  if (JSON.stringify(fa.override) !== JSON.stringify(fb.override)) add("featured.ovr", "featured", "content/pages/home.json", "Featured banner · price", fa.override ? `${money(fa.override.value)} (override)` : "Tier price", fb.override ? `${money(fb.override.value)} (override)` : `Tier price · ${money(featuredPrice(b))}`, ["Home"]);
  b.spotlight.forEach((s, i) => {
    const o = a.spotlight[i];
    if (o.label !== s.label) add(`spot.${i}.label`, "game:" + s.id, "content/pages/home.json", `Spotlight · ${b.games[s.id].name} label`, o.label, s.label, ["Home"]);
    if (o.blurb !== s.blurb) add(`spot.${i}.blurb`, "game:" + s.id, "content/pages/home.json", `Spotlight · ${b.games[s.id].name} text`, o.blurb, s.blurb, ["Home"]);
  });
  b.perks.forEach((p, i) => {
    const o = a.perks[i];
    if (o.title !== p.title || o.desc !== p.desc) add("perk." + i, "perk:" + i, "content/pages/home.json", `Perk · ${p.title}`, `${o.title}: ${o.desc}`, `${p.title}: ${p.desc}`, ["Home"]);
  });
  b.faq.forEach((f, i) => {
    const o = a.faq[i];
    if (o.q !== f.q || o.a !== f.a) add("faq." + i, "faq:" + i, "content/pages/faq.json", `FAQ · ${f.q}`, `${o.q} ${o.a}`, `${f.q} ${f.a}`, ["Home", "Help"]);
  });
  if (a.about.story !== b.about.story) add("about.story", "about:story", "content/pages/about.json", "About · Our Story", a.about.story || "(empty)", b.about.story || "(empty)", ["About"]);
  if (a.about.team.join() !== b.about.team.join()) add("about.team", "about:team", "content/pages/about.json", "About · team", a.about.team.join(", "), b.about.team.join(", "), ["About"]);
  return out;
}
function pagesFor(id) {
  const p = [];
  if (state.draft.spotlight.some((s) => s.id === id)) p.push("Home spotlight");
  if (state.draft.popular.includes(id)) p.push("Home popular");
  if (state.draft.featured.game === id) p.push("Home featured");
  p.push("Games", "/games/" + id);
  return p;
}
const changedBinds = () => new Set(changes().map((c) => c.bind));

/* Drift: prices kept as overrides during extraction so the site rendered identically. */
function drifts(c = state.draft) {
  const d = [];
  for (const g of Object.values(c.games)) if (g.override) d.push({ bind: "game:" + g.id, title: `${g.name} price drift`, text: `${g.override.where} show ${money(g.override.value)}, but its plans start at ${money(tierPrice(c, g))}.` });
  if (c.featured.override) d.push({ bind: "featured", title: `${c.games[c.featured.game].name} featured price drift`, text: `The featured banner shows ${money(c.featured.override.value)}, but its plans start at ${money(tierPrice(c, c.games[c.featured.game]))}.` });
  if (!c.about.story) d.push({ bind: "about:story", title: "About page has no story", text: "Our Story is empty and the team lists two placeholders.", page: "about" });
  return d;
}

/* Old → new price for a changed region, so the proof reads at any frame zoom. */
function deltaFor(bind) {
  const L = state.live, D = state.draft;
  let a, b;
  if (bind === "featured") { a = featuredPrice(L); b = featuredPrice(D); }
  else if (bind.startsWith("game:")) {
    const id = bind.slice(5), games = state.page === "games";
    a = games ? tierPrice(L, L.games[id]) : cardPrice(L, id);
    b = games ? tierPrice(D, D.games[id]) : cardPrice(D, id);
  }
  return a !== undefined && a !== b ? ` · ${money(a)} → ${money(b)}` : "";
}

/* The embedded Example Hosting site, rendered from content. */
function siteHTML(c, side, chg) {
  const mark = (bind) => {
    const cls = [];
    if (chg.has(bind)) cls.push(side === "draft" ? "is-changed" : "is-replaced");
    if (side === "draft" && chg.has(bind) && !state.prevChg.has(bind)) cls.push("is-new");
    if (state.sel === bind) cls.push("is-selected");
    const d = chg.has(bind) ? ` data-delta="${esc((side === "draft" ? "Changed" : "In draft") + deltaFor(bind))}"` : "";
    return `data-bind="${bind}" class="bindable ${cls.join(" ")}"${d}`;
  };
  const flag = (has) => (has ? `<span class="drift-flag">${icon("alert")}Price drift</span>` : "");
  const priceSpan = (old, now, changed) => (side === "live" && changed && old !== now ? `<s>${money(now)}</s>` : money(now));
  const nav = `<header class="s-nav"><span class="s-logo">Example Hosting<small>GAME SERVER HOSTING</small></span><nav><span>HOME</span><span>GAMES</span><span>COMPANY</span><span>HELP</span></nav><span class="s-login">LOG IN</span></header>`;
  const foot = `<footer class="s-foot"><span class="s-logo">Example Hosting</span><p>Premium game server hosting with 99.9% uptime, DDoS protection, and 24/7 support.</p><p class="s-copy">© 2026 EXAMPLE HOSTING</p></footer>`;
  const dp = side === "live" ? state.draft : state.live; // the other side, for struck old values
  if (state.page === "games") {
    const list = Object.values(c.games);
    return nav + `<section class="s-sec"><h2 class="s-h2">ALL GAMES</h2><p class="s-sub">${list.length} games ready to host</p><div class="s-grid4">${list.map((g) => `<article ${mark("game:" + g.id)}><img src="${art(c, g)}" alt="" loading="lazy"><div class="s-card-b"><h3>${esc(g.name)}</h3><p>${esc(g.desc)}</p><span class="s-price">from ${priceSpan(tierPrice(dp, dp.games[g.id]), tierPrice(c, g), chg.has("game:" + g.id) || chg.has("ladder"))}/mo</span></div></article>`).join("")}</div></section>` + foot;
  }
  if (state.page === "about") {
    const a = c.about;
    return nav + `<section class="s-sec s-about"><h2 class="s-h2 s-cyan">ABOUT EXAMPLE HOSTING</h2><div ${mark("about:story")}><div class="s-box"><h3 class="s-yellow">Our Story</h3>${a.story ? `<p>${esc(a.story)}</p>` : `<p class="s-empty">&nbsp;</p>`}</div></div><h3 class="s-h3 s-yellow">Meet The Team</h3><div ${mark("about:team")}><div class="s-team">${a.team.map((t) => `<div class="s-member"><span></span>${esc(t)}</div>`).join("")}</div></div></section>` + foot;
  }
  const f = c.featured, fg = c.games[f.game];
  const fOld = featuredPrice(dp), fNow = featuredPrice(c);
  return nav +
    `<section ${mark("featured")}><div class="s-hero" style="--bg:url('${artOf(f.game === "hytale" ? "hytalefeatured.png" : fg.image)}')"><div class="s-hero-in"><p class="s-kick">FEATURED GAME</p><h2>${esc(f.title)}</h2><p>${esc(f.blurb)}</p><p class="s-kick">STARTING AT</p><p class="s-hero-price">${priceSpan(fOld, fNow, chg.has("featured"))}${flag(!!f.override)}</p><span class="s-btn">VIEW PLANS</span></div></div></section>` +
    `<section class="s-sec"><div class="s-spot">${c.spotlight.map((s) => { const g = c.games[s.id]; return `<article ${mark("game:" + s.id)}><img src="${art(c, g)}" alt="" loading="lazy"><span class="s-label">${esc(s.label)}</span><h3>${esc(g.name)}</h3><p>${esc(s.blurb)}</p><span class="s-price">FROM ${priceSpan(cardPrice(dp, s.id), cardPrice(c, s.id), chg.has("game:" + s.id) || chg.has("ladder"))} /mo</span>${flag(!!g.override)}<span class="s-btn s-btn-sm">GET SERVER</span></article>`; }).join("")}</div></section>` +
    `<section class="s-sec"><h2 class="s-h2">Our Perks</h2><div class="s-grid3">${c.perks.map((p, i) => `<div ${mark("perk:" + i)}><div class="s-perk"><h3>${esc(p.title)}</h3><p>${esc(p.desc)}</p></div></div>`).join("")}</div></section>` +
    `<section class="s-sec"><h2 class="s-h2">Popular Games</h2><p class="s-sub">Start hosting your favorite games today</p><div class="s-grid4">${c.popular.map((id) => { const g = c.games[id]; return `<article ${mark("game:" + id)}><img src="${art(c, g)}" alt="" loading="lazy"><div class="s-card-b"><h3>${esc(g.name)}</h3><span class="s-price">from ${priceSpan(cardPrice(dp, id), cardPrice(c, id), chg.has("game:" + id) || chg.has("ladder"))}/mo</span>${flag(!!g.override)}</div></article>`; }).join("")}</div></section>` +
    `<section class="s-sec"><h2 class="s-h2">Frequently Asked Questions</h2><div class="s-faq">${c.faq.map((q, i) => `<div ${mark("faq:" + i)}><details class="s-q"${i === 0 ? " open" : ""}><summary>${esc(q.q)}</summary><p>${esc(q.a)}</p></details></div>`).join("")}</div></section>` + foot;
}

/* Shell */
const NAV = [
  ["editor", "Editor", "editor"],
  ["content", "Content", "list"],
  ["assets", "Assets", "image"],
  ["changes", "Changes", "commit"],
  ["releases", "Releases", "release"],
  ["onboarding", "Onboarding report", "report"],
  ["connection", "Connection", "link"],
];
const AREAS = [
  ["Overview", "Health, resources and activity", "grid"],
  ["Infrastructure", "Servers, containers and deployments", "server"],
  ["Automation", "Procedures, actions and schedules", "flow"],
  ["Backup & recovery", "Database backups and recovery", "history"],
  ["Security & access", "Account security and identity providers", "shield"],
  ["Integrations", "Repositories, registries and APIs", "plug"],
  ["Websites", "Edit and publish sites you already run", "globe"],
];

function toast(msg) {
  const t = $("#toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toast.t);
  toast.t = setTimeout(() => (t.hidden = true), 4200);
}

function renderShell() {
  const n = changes().length;
  $("#site-rev").innerHTML = `Live <code>main @ ${state.liveSha}</code>`;
  $("#side-nav").innerHTML = NAV.map(([id, label, ic]) => {
    let badge = "";
    if (id === "changes" && n) badge = `<span class="badge">${n}</span>`;
    if (id === "onboarding") badge = `<span class="badge badge-warn">${drifts(state.live).length}</span>`;
    return `<a href="#${id}"${state.view === id ? ' aria-current="page"' : ""}>${icon(ic)}<span>${label}</span>${badge}</a>`;
  }).join("");
}

function render() {
  const v = location.hash.slice(1);
  state.view = NAV.some((x) => x[0] === v) ? v : "editor";
  renderShell();
  const main = $("#main");
  main.className = "view-" + state.view;
  main.innerHTML = { editor: viewEditor, content: viewContent, assets: viewAssets, changes: viewChanges, releases: viewReleases, onboarding: viewOnboarding, connection: viewConnection }[state.view]();
  bindView();
  if (state.view === "editor") { afterEditor(); state.prevChg = changedBinds(); }
}

/* Editor */
function metaLine() {
  const c = changes().length;
  return `<code>${PAGES[state.page][1]}</code> · Draft on <code>main @ ${state.liveSha}</code> · ${c ? `${c} unpublished change${c > 1 ? "s" : ""} · saved` : "no changes"}`;
}
const PAGES = { home: ["Home", "/"], games: ["Games", "/games"], about: ["About", "/about"] };
function viewEditor() {
  const n = changes().length, admin = state.role === "admin";
  return `<div class="ed-head">
    <div class="ed-title"><div class="ed-page"><label class="sr" for="page-pick">Page</label><select id="page-pick" class="page-pick">${Object.entries(PAGES).map(([k, [l]]) => `<option value="${k}"${state.page === k ? " selected" : ""}>${l}</option>`).join("")}</select></div><p class="ed-meta">${metaLine()}</p></div>
    <div class="seg" role="tablist" aria-label="Editing mode">
      <button role="tab" data-tab="content" aria-selected="${state.tab === "content"}">Content</button>
      <button role="tab" data-tab="code" aria-selected="${state.tab === "code"}" ${admin ? "" : 'aria-disabled="true" title="Code is available to administrators"'}>${admin ? "" : icon("lock", "ic-s")}Code</button>
    </div>
    <div class="seg" aria-label="Preview size">
      <button data-vp="desktop" aria-pressed="${state.viewport === "desktop"}" aria-label="Desktop preview">${icon("monitor")}</button>
      <button data-vp="phone" aria-pressed="${state.viewport === "phone"}" aria-label="Phone preview">${icon("phone")}</button>
    </div>
    ${state.tab === "content" || !admin ? `<div class="seg pane-switch" aria-label="Show"><button data-pane="live" aria-pressed="${state.pane === "live"}">Live</button><button data-pane="draft" aria-pressed="${state.pane === "draft"}">Draft${changedBinds().size ? ` · ${changedBinds().size}` : ""}</button></div>` : ""}
    <label class="fld-zoom" for="zoom"><span class="sr">Preview zoom</span><select id="zoom">${[["fit", "Fit width"], ["0.5", "50%"], ["0.75", "75%"], ["1", "100%"]].map(([v, l]) => `<option value="${v}"${state.zoom === v ? " selected" : ""}>${l}</option>`).join("")}</select></label>
    <label class="switch"><input type="checkbox" id="sync"${state.sync ? " checked" : ""}><span></span>Scroll together</label>
    <a class="btn btn-primary ed-review" href="#changes"${n ? "" : ' aria-disabled="true"'}>${n ? `Review ${n} change${n > 1 ? "s" : ""}` : "No changes"}</a>
  </div>
  <div class="ed-body">
    ${state.tab === "code" && admin ? codeView() : twinView()}
    <aside class="inspector" aria-label="Inspector">${inspector()}</aside>
  </div>`;
}
function twinView() {
  const chg = changedBinds(), n = chg.size;
  return `<div class="twin" data-pane="${state.pane}">
    <section class="frame frame-live" aria-label="Live site">
      <div class="frame-cap"><span><span class="dot dot-ok"></span><strong>Live</strong> example.com${PAGES[state.page][1] === "/" ? "" : PAGES[state.page][1]}</span><code>image ${state.liveSha}</code></div>
      <div class="frame-scroll" data-side="live"><div class="site-zoom ${state.viewport}"><div class="ws-site">${siteHTML(state.live, "live", chg)}</div></div></div>
    </section>
    <section class="frame frame-draft" aria-label="Draft preview">
      <div class="frame-cap"><span><span class="dot dot-draft"></span><strong>Draft</strong> preview build</span><span id="draft-status">${n ? `<span class="chg-count">${n} changed ${n > 1 ? "regions" : "region"}</span>` : "Matches live"}</span></div>
      <div class="frame-scroll" data-side="draft"><div class="site-zoom ${state.viewport}"><div class="ws-site">${siteHTML(state.draft, "draft", chg)}</div></div></div>
    </section>
  </div>`;
}
function codeView() {
  const sel = state.sel || "game:ark-evolved";
  let file = "content/games.json", obj, before;
  if (sel.startsWith("game:")) { const id = sel.slice(5); obj = codeGame(state.draft, id); before = codeGame(state.live, id); }
  else if (sel === "featured") { file = "content/pages/home.json"; obj = { featured: state.draft.featured }; before = { featured: state.live.featured }; }
  else if (sel.startsWith("about")) { file = "content/pages/about.json"; obj = state.draft.about; before = state.live.about; }
  else if (sel === "ladder") { file = "content/pricing.json"; obj = { ladder: state.draft.ladder }; before = { ladder: state.live.ladder }; }
  else { file = sel.startsWith("faq") ? "content/pages/faq.json" : "content/pages/home.json"; const [k, i] = sel.split(":"); const key = k === "faq" ? "faq" : "perks"; obj = state.draft[key][i]; before = state.live[key][i]; }
  const a = JSON.stringify(before, null, 2).split("\n"), b = JSON.stringify(obj, null, 2).split("\n");
  const lines = [];
  b.forEach((l, i) => { if (a[i] !== l && a[i] !== undefined) lines.push(["del", a[i]]); lines.push([a[i] === l ? "" : "add", l]); });
  const files = ["content/games.json", "content/pricing.json", "content/pages/home.json", "content/pages/faq.json", "content/pages/about.json", "src/app/components/Home.tsx", "src/app/components/Games.tsx", "src/app/components/GameDetails.tsx"];
  return `<div class="code">
    <nav class="code-files" aria-label="Files">${files.map((f) => `<span class="${f === file ? "on" : ""}">${icon(f.endsWith(".tsx") ? "code" : "list", "ic-s")}${f.replace("src/app/components/", "components/")}</span>`).join("")}</nav>
    <div class="code-main"><div class="code-cap"><code>${file}</code><span>Draft · branch <code>wmi/draft-${state.liveSha}</code></span></div>
      <pre class="code-pre" tabindex="0" aria-label="${file} with draft changes">${lines.map(([k, l], i) => `<span class="ln ${k}"><i>${i + 1}</i><b>${k === "add" ? "+" : k === "del" ? "−" : " "}</b>${esc(l)}</span>`).join("")}</pre>
      <p class="code-note">${icon("code", "ic-s")}Production uses the shared Monaco editor. Edits here join the same draft as Content.</p></div>
  </div>`;
}
function codeGame(c, id) {
  const g = c.games[id];
  return { id: g.id, name: g.name, desc: g.desc, category: g.category, tier: g.tier, image: g.imageFile ? "uploads/" + (g.imageName || "new.png") : g.image, ...(g.override ? { homePriceOverride: g.override.value } : {}) };
}

function inspector() {
  const sel = state.sel;
  const d = drifts().filter((x) => !x.page || x.page === state.page);
  if (!sel) {
    return `<h2 class="insp-h">Select something to edit</h2>
      <p class="muted">Click any outlined region in Live or Draft. Edits go to your draft; the live site stays as it is until you publish.</p>
      ${d.length ? `<h3 class="insp-sub">Needs attention on this page</h3><ul class="attn">${d.map((x) => `<li><button data-select="${x.bind}">${icon("alert", "ic-warn")}<span><strong>${esc(x.title)}</strong><small>${esc(x.text)}</small></span></button></li>`).join("")}</ul>` : `<p class="ok-line">${icon("check")}Nothing flagged on this page.</p>`}`;
  }
  if (sel.startsWith("game:")) return inspGame(sel.slice(5));
  if (sel === "featured") return inspFeatured();
  if (sel.startsWith("perk:")) { const i = +sel.slice(5), p = state.draft.perks[i]; return headInsp(p.title, "content/pages/home.json › perks[" + i + "]", ["Home"]) + field("Title", "perk-title", p.title, `data-path="perks.${i}.title"`) + area("Text", "perk-desc", p.desc, `data-path="perks.${i}.desc"`) + discard(sel); }
  if (sel.startsWith("faq:")) { const i = +sel.slice(4), q = state.draft.faq[i]; return headInsp("FAQ", "content/pages/faq.json › [" + i + "]", ["Home", "Help"]) + field("Question", "faq-q", q.q, `data-path="faq.${i}.q"`) + area("Answer", "faq-a", q.a, `data-path="faq.${i}.a"`, 6) + discard(sel); }
  if (sel === "about:story") return headInsp("Our Story", "content/pages/about.json › story", ["About"]) + (state.draft.about.story ? "" : `<p class="note note-warn">${icon("alert", "ic-warn")}Empty on the live site.</p>`) + area("Story", "story", state.draft.about.story, `data-path="about.story" placeholder="Tell visitors who runs Example Hosting and why."`, 8) + discard(sel);
  if (sel === "about:team") return headInsp("Team", "content/pages/about.json › team", ["About"]) + state.draft.about.team.map((t, i) => field("Member " + (i + 1), "tm" + i, t, `data-path="about.team.${i}"`)).join("") + discard(sel);
  return "";
}
const headInsp = (title, src, pages) => `<div class="insp-top"><h2 class="insp-h">${esc(title)}</h2><button class="icon-btn" data-select="" aria-label="Close inspector">${icon("x")}</button></div><p class="src"><code>${esc(src)}</code></p><p class="appears">${pages.map((p) => `<span>${esc(p)}</span>`).join("")}</p>`;
const field = (label, id, val, attrs) => `<label class="fld" for="${id}">${label}<input id="${id}" value="${esc(val)}" ${attrs}></label>`;
const area = (label, id, val, attrs, rows = 3) => `<label class="fld" for="${id}">${label}<textarea id="${id}" rows="${rows}" ${attrs}>${esc(val)}</textarea></label>`;
const discard = (bind) => (changedBinds().has(bind) ? `<button class="btn btn-quiet" data-discard="${bind}">${icon("undo")}Discard changes here</button>` : "");

function inspGame(id) {
  const g = state.draft.games[id], spot = state.draft.spotlight.findIndex((s) => s.id === id);
  const price = tierPrice(state.draft, g);
  return headInsp(g.name, `content/games.json › ${id}`, pagesFor(id)) +
    (g.override ? `<div class="note note-warn">${icon("alert", "ic-warn")}<div><strong>Price drift</strong><p>${esc(g.override.where)} show ${money(g.override.value)}. Plans for ${esc(g.name)} start at ${money(price)}.</p><button class="btn btn-sm" data-fix="${id}">Use tier price · ${money(price)}</button></div></div>` : "") +
    `<div class="img-row"><img src="${art(state.draft, g)}" alt=""><div><strong>${esc(g.imageName || g.image)}</strong><small>Card and detail page image</small><a class="link" href="#assets" data-asset="${g.image}">Replace image</a></div></div>` +
    field("Name", "g-name", g.name, `data-path="games.${id}.name"`) +
    area("Description", "g-desc", g.desc, `data-path="games.${id}.desc"`) +
    `<fieldset class="fld tiers"><legend>Tier <small>sets every plan price for this game</small></legend><div class="tier-row">${Object.entries(TIERS).map(([k, t]) => `<label><input type="radio" name="tier" value="${k}"${g.tier === k ? " checked" : ""}><span>${t.label}<small>${t.min} GB · ${money(state.draft.ladder[t.min])}</small></span></label>`).join("")}</div></fieldset>
    <p class="resolved">Starts at <strong>${money(g.override ? g.override.value : price)}</strong>/mo ${g.override ? '<span class="tag tag-warn">override</span>' : `<span class="tag">from price ladder</span>`}</p>` +
    (spot >= 0 ? `<h3 class="insp-sub">Home spotlight</h3>` + field("Label", "s-label", state.draft.spotlight[spot].label, `data-path="spotlight.${spot}.label"`) + area("Spotlight text", "s-blurb", state.draft.spotlight[spot].blurb, `data-path="spotlight.${spot}.blurb"`) : "") +
    `<label class="fld" for="g-cat">Category<select id="g-cat" data-path="games.${id}.category">${["Sandbox", "Survival", "Building", "Shooter", "Racing", "Simulation"].map((c) => `<option${c === g.category ? " selected" : ""}>${c}</option>`).join("")}</select></label>` +
    discard("game:" + id);
}
function inspFeatured() {
  const f = state.draft.featured, g = state.draft.games[f.game];
  return headInsp("Featured game", "content/pages/home.json › featured", ["Home"]) +
    (f.override ? `<div class="note note-warn">${icon("alert", "ic-warn")}<div><strong>Price drift</strong><p>The banner shows ${money(f.override.value)}. Plans for ${esc(g.name)} start at ${money(tierPrice(state.draft, g))}.</p><button class="btn btn-sm" data-fix="featured">Use tier price · ${money(tierPrice(state.draft, g))}</button></div></div>` : "") +
    `<label class="fld" for="f-game">Game<select id="f-game">${Object.values(state.draft.games).map((x) => `<option value="${x.id}"${x.id === f.game ? " selected" : ""}>${esc(x.name)}</option>`).join("")}</select></label>` +
    field("Title", "f-title", f.title, 'data-path="featured.title"') + area("Text", "f-blurb", f.blurb, 'data-path="featured.blurb"', 4) +
    `<p class="resolved">Starting at <strong>${money(featuredPrice(state.draft))}</strong>/mo ${f.override ? '<span class="tag tag-warn">override</span>' : '<span class="tag">from price ladder</span>'}</p>` + discard("featured");
}

function setPath(path, value) {
  const parts = path.split(".");
  let o = state.draft;
  while (parts.length > 1) o = o[parts.shift()];
  o[parts[0]] = value;
}
function discardBind(bind) {
  const L = state.live, D = state.draft;
  if (bind.startsWith("game:")) {
    const id = bind.slice(5);
    D.games[id] = clone(L.games[id]);
    D.spotlight.forEach((s, i) => { if (s.id === id) D.spotlight[i] = clone(L.spotlight[i]); });
  } else if (bind === "featured") D.featured = clone(L.featured);
  else if (bind === "ladder") D.ladder = clone(L.ladder);
  else if (bind.startsWith("about")) D.about = clone(L.about);
  else { const [k, i] = bind.split(":"); const key = k === "faq" ? "faq" : "perks"; D[key][i] = clone(L[key][i]); }
}

/* Re-render only the frames and inspector chrome while typing. */
let pending;
function refreshPreview(keepInspector) {
  const tw = $(".twin");
  if (!tw) return;
  const chg = changedBinds(), n = chg.size;
  const st = $$(".frame-scroll").map((el) => el.scrollTop);
  $(".frame-live .ws-site").innerHTML = siteHTML(state.live, "live", chg);
  $(".frame-draft .ws-site").innerHTML = siteHTML(state.draft, "draft", chg);
  state.prevChg = chg;
  $$(".frame-scroll").forEach((el, i) => (el.scrollTop = st[i]));
  const ds = $("#draft-status");
  ds.innerHTML = `<span class="building">${icon("sync", "spin")}Updating preview</span>`;
  clearTimeout(pending);
  pending = setTimeout(() => (ds.innerHTML = n ? `<span class="chg-count">${n} changed ${n > 1 ? "regions" : "region"}</span>` : "Matches live"), reduceMotion ? 0 : 650);
  const rv = $(".ed-review"), c = changes().length;
  rv.textContent = c ? `Review ${c} change${c > 1 ? "s" : ""}` : "No changes";
  c ? rv.removeAttribute("aria-disabled") : rv.setAttribute("aria-disabled", "true");
  const ps = $(".pane-switch [data-pane=draft]");
  if (ps) ps.textContent = "Draft" + (n ? ` · ${n}` : "");
  const meta = $(".ed-meta");
  if (meta) meta.innerHTML = metaLine();
  renderShell();
  if (!keepInspector) { $(".inspector").innerHTML = inspector(); bindInspector(); }
}

function select(bind) {
  state.sel = bind || null;
  if (bind === "about:story" || bind === "about:team") state.page = "about";
  if (bind && bind.startsWith("game:") && state.page !== "games") {
    const id = bind.slice(5), onHome = pagesFor(id).some((p) => p.startsWith("Home"));
    if (!onHome || state.page === "about") state.page = onHome ? "home" : "games";
  }
  if (location.hash !== "#editor") history.pushState(null, "", "#editor");
  render();
  for (const fr of $$(".frame")) {
    const el = fr.querySelector(`[data-bind="${CSS.escape(bind || "")}"]`);
    if (el) el.scrollIntoView({ block: "center", inline: "center", behavior: reduceMotion ? "auto" : "smooth" });
  }
  const first = $(".inspector input, .inspector textarea, .inspector select, .inspector button");
  if (first && bind) first.focus({ preventScroll: true });
}

function afterEditor() {
  const scrolls = $$(".frame-scroll");
  const fit = () => scrolls.forEach((el) => {
    const z = el.querySelector(".site-zoom"), w = z.classList.contains("phone") ? 390 : 1100;
    const zz = state.zoom === "fit" ? Math.min(1, (el.clientWidth - 2) / w) : +state.zoom;
    z.style.setProperty("--z", zz.toFixed(4));
    el.classList.toggle("panning", state.zoom !== "fit");
  });
  fit();
  if (window.ResizeObserver) { const ro = new ResizeObserver(fit); scrolls.forEach((s) => ro.observe(s)); }
  let lock = false;
  scrolls.forEach((el) => el.addEventListener("scroll", () => {
    if (!state.sync || lock) return;
    const other = scrolls.find((x) => x !== el);
    const r = el.scrollTop / Math.max(1, el.scrollHeight - el.clientHeight);
    lock = true;
    other.scrollTop = r * (other.scrollHeight - other.clientHeight);
    other.scrollLeft = el.scrollLeft;
    requestAnimationFrame(() => (lock = false));
  }, { passive: true }));
  $$(".twin").forEach((tw) => tw.addEventListener("click", (e) => {
    const b = e.target.closest("[data-bind]");
    if (e.target.closest("summary")) e.preventDefault();
    if (b) select(b.dataset.bind);
  }));
  bindInspector();
}

function bindInspector() {
  $$(".inspector [data-path]").forEach((el) => el.addEventListener("input", () => { setPath(el.dataset.path, el.value); refreshPreview(true); updateDiscard(); }));
  $$(".inspector select[data-path]").forEach((el) => el.addEventListener("change", () => { setPath(el.dataset.path, el.value); refreshPreview(true); }));
  $$(".inspector [name=tier]").forEach((el) => el.addEventListener("change", () => {
    const id = state.sel.slice(5);
    state.draft.games[id].tier = el.value;
    refreshPreview();
    $(`.inspector [name=tier][value=${el.value}]`).focus();
  }));
  const fg = $("#f-game");
  if (fg) fg.addEventListener("change", () => {
    const f = state.draft.featured, g = state.draft.games[fg.value];
    f.game = g.id; f.title = g.name; f.override = null;
    refreshPreview();
  });
  $$(".inspector [data-fix]").forEach((b) => b.addEventListener("click", () => {
    const k = b.dataset.fix;
    if (k === "featured") state.draft.featured.override = null; else state.draft.games[k].override = null;
    refreshPreview();
    toast("Price now comes from the tier. Live still shows the old price until you publish.");
    $(".inspector .resolved")?.setAttribute("tabindex", "-1");
    $(".inspector .resolved")?.focus();
  }));
  $$(".inspector [data-discard]").forEach((b) => b.addEventListener("click", () => { discardBind(b.dataset.discard); render(); toast("Draft changes discarded for this item."); }));
  $$(".inspector [data-select]").forEach((b) => b.addEventListener("click", () => select(b.dataset.select)));
  $$(".inspector [data-asset]").forEach((a) => a.addEventListener("click", () => (state.assetSel = a.dataset.asset)));
}
function updateDiscard() {
  const has = changedBinds().has(state.sel), btn = $(".inspector [data-discard]");
  if (has && !btn) { $(".inspector").insertAdjacentHTML("beforeend", discard(state.sel)); bindInspector(); }
  if (!has && btn) btn.remove();
}

/* Content */
function viewContent() {
  const tabs = [["games", "Games"], ["ladder", "Price ladder"], ["home", "Home sections"], ["faq", "FAQ"], ["about", "About"]];
  let body = "";
  if (state.contentTab === "games") {
    const q = state.gameQuery.toLowerCase();
    const rows = Object.values(state.draft.games).filter((g) => (!q || g.name.toLowerCase().includes(q)) && (state.gameTier === "all" || g.tier === state.gameTier));
    const chg = changedBinds();
    body = `<div class="filters"><label class="fld fld-inline" for="gq">Search<input id="gq" type="search" value="${esc(state.gameQuery)}" placeholder="Game name"></label>
      <label class="fld fld-inline" for="gt">Tier<select id="gt"><option value="all">All tiers</option>${Object.entries(TIERS).map(([k, t]) => `<option value="${k}"${state.gameTier === k ? " selected" : ""}>${t.label}</option>`).join("")}</select></label><span class="muted">${rows.length} of 48 games</span></div>
      <div class="table-wrap"><table><thead><tr><th scope="col">Game</th><th scope="col">Category</th><th scope="col">Tier</th><th scope="col" class="num">Starts at</th><th scope="col">On Home</th><th scope="col">Status</th></tr></thead><tbody>
      ${rows.length ? rows.map((g) => { const home = pagesFor(g.id).filter((p) => p.startsWith("Home")).map((p) => p.replace("Home ", "")).join(", "); return `<tr><td><button class="row-link" data-select="game:${g.id}"><img src="${art(state.draft, g)}" alt="" loading="lazy">${esc(g.name)}</button></td><td>${g.category}</td><td>${TIERS[g.tier].label}</td><td class="num">${money(tierPrice(state.draft, g))}</td><td>${home || "<span class=muted>—</span>"}</td><td>${g.override ? `<span class="tag tag-warn">${icon("alert", "ic-s")}Price drift</span>` : chg.has("game:" + g.id) ? '<span class="tag tag-chg">Changed</span>' : '<span class="muted">Live</span>'}</td></tr>`; }).join("") : `<tr><td colspan="6" class="empty">No games match. <button class="link" id="clear-f">Clear filters</button></td></tr>`}</tbody></table></div>`;
  } else if (state.contentTab === "ladder") {
    body = `<p class="lede">One price list for every game. A game's tier picks its cheapest plan; every larger plan comes from the same ladder.</p><div class="table-wrap"><table class="ladder"><thead><tr><th scope="col">Plan RAM</th><th scope="col">Monthly price</th><th scope="col">Starting price for</th></tr></thead><tbody>${LADDER.map(([gb]) => { const users = Object.values(state.draft.games).filter((g) => TIERS[g.tier].min === gb); const t = Object.values(TIERS).find((x) => x.min === gb); return `<tr><td>${gb} GB${t ? ` <span class="tag">${t.label} minimum</span>` : ""}</td><td><label class="sr" for="lad${gb}">${gb} GB price</label><span class="money-in">$<input id="lad${gb}" inputmode="decimal" data-ladder="${gb}" value="${state.draft.ladder[gb].toFixed(2)}"></span>${state.draft.ladder[gb] !== state.live.ladder[gb] ? `<s class="muted">${money(state.live.ladder[gb])}</s>` : ""}</td><td>${users.length ? `${users.length} games` : '<span class="muted">Larger plans only</span>'}</td></tr>`; }).join("")}</tbody></table></div><p class="muted small">Display prices only. Changing these does not change what billing charges.</p>`;
  } else {
    const lists = {
      home: [["featured", "Featured game", state.draft.games[state.draft.featured.game].name], ...state.draft.spotlight.map((s) => ["game:" + s.id, "Spotlight", state.draft.games[s.id].name]), ...state.draft.perks.map((p, i) => ["perk:" + i, "Perk", p.title])],
      faq: state.draft.faq.map((f, i) => ["faq:" + i, "Question", f.q]),
      about: [["about:story", "Our Story", state.draft.about.story ? state.draft.about.story.slice(0, 60) + "…" : "Empty"], ["about:team", "Team", state.draft.about.team.join(", ")]],
    }[state.contentTab];
    body = `<ul class="rec-list">${lists.map(([b, k, t]) => `<li><button data-select="${b}"><span class="muted">${k}</span><strong>${esc(t)}</strong>${icon("arrow", "ic-s")}</button></li>`).join("")}</ul>`;
  }
  return `<div class="page-head"><h1>Content</h1><p class="muted">Everything your site shows, from its content files. Open any item to edit it with the preview beside it.</p></div>
    <div class="tabs" role="tablist">${tabs.map(([k, l]) => `<button role="tab" data-ctab="${k}" aria-selected="${state.contentTab === k}">${l}</button>`).join("")}</div>
    <section class="panel panel-pad">${body}</section>`;
}

/* Assets */
function viewAssets() {
  const q = state.assetQuery.toLowerCase();
  const all = Object.values(state.draft.games);
  const list = all.filter((g) => !q || g.name.toLowerCase().includes(q) || g.image.includes(q));
  const sel = all.find((g) => g.image === state.assetSel) || all[0];
  const users = all.filter((g) => g.image === sel.image);
  return `<div class="page-head"><h1>Assets</h1><p class="muted">Images in <code>public/images</code>. Replacing one shows everywhere it appears before anything changes.</p></div>
  <div class="assets">
    <section class="panel"><div class="filters panel-pad-x"><label class="fld fld-inline" for="aq">Search<input id="aq" type="search" value="${esc(state.assetQuery)}" placeholder="Name or file"></label><span class="muted">${list.length} images · games</span></div>
      <div class="asset-grid">${list.length ? list.map((g) => `<button class="asset${g.image === sel.image ? " on" : ""}" data-pick="${g.image}" aria-pressed="${g.image === sel.image}"><img src="${art(state.draft, g)}" alt="" loading="lazy"><span>${esc(g.name)}<small>${esc(g.imageName || g.image)}</small></span>${g.imageFile ? '<span class="tag tag-chg">Replaced</span>' : ""}</button>`).join("") : `<p class="empty">No images match “${esc(state.assetQuery)}”.</p>`}</div></section>
    <aside class="panel asset-side" aria-label="Selected image">
      <img class="asset-big" src="${art(state.draft, sel)}" alt="${esc(sel.name)} artwork">
      <h2>${esc(sel.imageName || sel.image)}</h2><p class="src"><code>public/images/games/${esc(sel.image)}</code></p>
      <h3 class="insp-sub">Used by</h3><ul class="plain">${users.map((g) => `<li>${esc(g.name)} · <span class="muted">${pagesFor(g.id).length} places</span></li>`).join("")}</ul>
      <label class="btn btn-primary file-btn">${icon("upload")}Replace image<input type="file" accept="image/png,image/jpeg,image/webp" id="replace"></label>
      ${sel.imageFile ? `<button class="btn btn-quiet" id="undo-img">${icon("undo")}Keep the original</button>` : ""}
      <p class="muted small">The new file is checked for type and size, then committed with your other changes. It previews in Draft right away.</p>
    </aside>
  </div>`;
}

/* Changes: review and publish */
const STEPS = [
  ["Commit to main", (p) => `<code>${p.sha}</code> · ${lastChanges.length} change${lastChanges.length === 1 ? "" : "s"} in ${new Set(lastChanges.map((c) => c.file)).size} files`],
  ["CI build", () => "GitLab pipeline · build-image (Kaniko)"],
  ["Image pushed", (p) => `<code>registry.example.com/…/public_website:${p.sha}</code>`],
  ["Redeploy", (p) => `Container <code>public_website</code> → <code>:${p.sha}</code>`],
  ["Health check", () => "GET / → 200 · GET /games → 200"],
];
let lastChanges = [];
function viewChanges() {
  const list = changes(), p = state.publish, admin = state.role === "admin";
  if ((p.stage === "done" && list.length) || (p.stage === "review" && !list.length)) { p.stage = "draft"; p.requestedBy = null; p.message = ""; }
  if (p.stage === "publishing" || p.stage === "done" || p.stage === "failed") return publishView();
  if (!list.length) return `<div class="page-head"><h1>Changes</h1></div><section class="panel empty-state">${icon("commit", "ic-xl")}<h2>No changes in your draft</h2><p class="muted">Edit content in the editor and your changes collect here for review.</p><a class="btn btn-primary" href="#editor">Open the editor</a></section>`;
  const files = [...new Set(list.map((c) => c.file))];
  const msg = p.message || suggestMessage(list);
  return `<div class="page-head"><h1>Review changes</h1><p class="muted">${list.length} change${list.length > 1 ? "s" : ""} in ${files.length} file${files.length > 1 ? "s" : ""}. Publishing makes one commit, builds one image and redeploys it.</p></div>
  <div class="review">
    <section class="panel">${files.map((f) => `<div class="file-group"><h2 class="file-h"><code>${f}</code></h2>${list.filter((c) => c.file === f).map((c) => `<div class="chg"><div class="chg-top"><strong>${esc(c.label)}</strong><button class="link" data-select="${c.bind}">Show in editor</button></div><div class="diff"><div class="d-old"><span class="sr">Before: </span>${esc(c.from)}</div><div class="d-new"><span class="sr">After: </span>${esc(c.to)}</div></div><p class="appears">${c.pages.map((x) => `<span>${esc(x)}</span>`).join("")}</p></div>`).join("")}</div>`).join("")}</section>
    <aside class="panel panel-pad publish">
      <h2>Publish</h2>
      <label class="fld" for="msg">Commit message<input id="msg" value="${esc(msg)}"></label>
      <dl class="facts"><dt>Branch</dt><dd><code>main</code></dd><dt>Builds with</dt><dd>GitLab CI · Dockerfile</dd><dt>Deploys</dt><dd><code>public_website</code> by commit tag</dd><dt>Live now</dt><dd><code>${state.liveSha}</code></dd></dl>
      ${p.stage === "review" ? `<p class="note">${icon("eye")}Review requested by ${p.requestedBy}.</p>` : ""}
      ${admin
        ? `<button class="btn btn-primary btn-block" id="publish">${p.stage === "review" ? "Approve and publish" : "Publish"}</button><p class="muted small">${p.stage === "review" ? "Your approval is recorded with the release." : "You can publish your own change as an administrator; it is recorded as self-approved."}</p>`
        : p.stage === "review" ? `<button class="btn btn-block" disabled>Waiting for an administrator</button><button class="btn btn-quiet btn-block" id="withdraw">Withdraw request</button>` : `<button class="btn btn-primary btn-block" id="request">Request review</button><p class="muted small">An administrator approves before anything goes live.</p>`}
      <label class="check"><input type="checkbox" id="fail"${p.failNext ? " checked" : ""}> Simulate a failed build</label>
    </aside>
  </div>`;
}
function suggestMessage(list) {
  if (list.every((c) => /price|tier|ladder/i.test(c.label))) return "Fix displayed game prices";
  return "Update website content" + (list.length === 1 ? ": " + list[0].label : "");
}
const clock = (t) => new Date(t).toTimeString().slice(0, 8);
function publishView() {
  const p = state.publish;
  const dur = (i) => (p.times[i + 1] ? ((p.times[i + 1] - p.times[i]) / 1000).toFixed(1) + " s" : "");
  return `<div class="page-head"><h1>${p.stage === "done" ? "Published" : p.stage === "failed" ? "Publish stopped" : "Publishing"}</h1><p class="muted">${esc(p.message)}</p></div>
  <div class="pub">
  <section class="panel panel-pad">
    ${p.stage === "done" ? `<div class="live-flip"><span class="dot dot-ok"></span><div><strong>Live now serves <code>${p.sha}</code></strong><small>was <code>${p.prev}</code> · Live and Draft match</small></div><a class="btn btn-primary" href="#editor">See it in the editor</a></div>` : ""}
    <ol class="track">${STEPS.map(([t, d], i) => { const s = i < p.step || p.stage === "done" ? "done" : i === p.step ? (p.stage === "failed" ? "fail" : "run") : "wait"; const tm = s === "wait" || !p.times[i] ? "" : `<span class="st-time">${clock(p.times[i])}${s === "done" && dur(i) ? " · " + dur(i) : ""}</span>`; return `<li class="st-${s}"><span class="st-dot">${s === "done" ? icon("check") : s === "fail" ? icon("x") : s === "run" ? icon("sync", "spin") : ""}</span><div><strong>${t}${tm}</strong><small>${s === "wait" ? "Waiting" : d(p)}</small></div></li>`; }).join("")}</ol>
    ${p.stage === "failed" ? `<div class="note note-bad">${icon("alert")}<div><strong>The image did not build</strong><p><code>pnpm install --frozen-lockfile</code> exited with code 1 (simulated). Nothing was deployed: example.com still serves <code>${state.liveSha}</code>. Your commit <code>${p.sha}</code> is on main, so the next successful build includes it.</p><div class="row"><button class="btn btn-primary" id="retry">Retry the build</button><a class="btn" href="#releases">See releases</a></div></div></div>` : ""}
    ${p.stage === "done" ? `<p class="muted small">The previous release, <code>${p.prev}</code>, stays available to redeploy from <a href="#releases">Releases</a>.</p>` : ""}
    <p class="sr" aria-live="polite">${p.stage === "done" ? "Published" : p.stage === "failed" ? "Build failed" : STEPS[p.step]?.[0] || ""}</p>
  </section>
  <section class="panel log-panel"><h2 class="panel-h">Log <span class="muted small">simulated</span></h2><pre class="log" tabindex="0" aria-label="Publish log">${p.log.map(([t, l, k]) => `<span class="log-l ${k || ""}"><i>${clock(t)}</i>${esc(l)}</span>`).join("")}</pre></section>
  </div>`;
}
function runPublish(fromStep = 0) {
  const p = state.publish;
  p.stage = "publishing";
  p.step = fromStep;
  if (!fromStep) { p.times = []; p.log = []; p.prev = state.liveSha; }
  const LOG = [
    () => [`git push origin main → ${p.sha} (${lastChanges.length} change${lastChanges.length === 1 ? "" : "s"})`],
    () => ["pipeline #412 started: build-image", "pnpm install --frozen-lockfile", "vite build → dist/", "go build caddy (cached)"],
    () => [`pushed registry.example.com/acme/public_website:${p.sha}`],
    () => [`pull :${p.sha} · recreate public_website · port 3000 → 80`],
    () => ["GET / 200 · GET /games 200 · GET /games/ark-evolved 200"],
  ];
  p.times[fromStep] = Date.now();
  LOG[fromStep]().forEach((l) => p.log.push([Date.now(), l]));
  render();
  const STEP_MS = [900, 2600, 800, 1500, 700];
  const tick = () => {
    if (state.publish !== p || p.stage !== "publishing") return;
    if (p.step === 1 && p.failNext) { p.stage = "failed"; p.failNext = false; p.log.push([Date.now(), "error: pnpm install --frozen-lockfile exited 1", "bad"], [Date.now(), `nothing deployed · public_website still on :${state.liveSha}`, "bad"]); render(); return; }
    p.step++;
    p.times[p.step] = Date.now();
    if (p.step < STEPS.length) LOG[p.step]().forEach((l) => p.log.push([Date.now(), l]));
    else p.log.push([Date.now(), `live: example.com serves ${p.sha}`, "ok"]);
    if (p.step >= STEPS.length) {
      p.stage = "done";
      state.live = clone(state.draft);
      state.releases.unshift({ sha: p.sha, msg: p.message, by: (p.requestedBy ? p.requestedBy + " · approved by Kyle" : "Kyle"), when: "Just now", note: `${lastChanges.length} changes` });
      state.liveSha = p.sha;
      state.sel = null;
    }
    render();
    if (p.stage === "publishing") setTimeout(tick, reduceMotion ? 300 : STEP_MS[p.step] || 900);
  };
  setTimeout(tick, reduceMotion ? 300 : STEP_MS[fromStep]);
}

/* Releases */
function viewReleases() {
  const admin = state.role === "admin";
  return `<div class="page-head"><h1>Releases</h1><p class="muted">Each release is one commit and the image built from it.</p></div>
  <section class="panel"><div class="table-wrap"><table><thead><tr><th scope="col">Commit</th><th scope="col">Change</th><th scope="col">By</th><th scope="col">When</th><th scope="col">State</th><th scope="col"><span class="sr">Actions</span></th></tr></thead><tbody>
  ${state.releases.map((r) => `<tr><td><code>${r.sha}</code></td><td><strong>${esc(r.msg)}</strong><small class="muted block">${esc(r.note)}</small></td><td>${esc(r.by)}</td><td>${esc(r.when)}</td><td>${r.sha === state.liveSha ? '<span class="tag tag-ok">Live</span>' : '<span class="muted">Previous</span>'}</td><td>${r.sha === state.liveSha ? "" : admin ? `<button class="btn btn-sm" data-redeploy="${r.sha}"${r.premap ? ' data-premap="1"' : ""}>Redeploy</button>` : ""}</td></tr>`).join("")}
  </tbody></table></div></section>`;
}

/* Onboarding report */
function viewOnboarding() {
  const admin = state.role === "admin";
  const live = drifts(state.live);
  const findings = [
    ...live.map((d) => ({ sev: "warn", title: d.title, text: d.text, action: `<button class="btn btn-sm" data-select="${d.bind}">Fix in editor</button>` })),
    { sev: "warn", title: "/pricing shows a different price list", text: "Pricing.tsx lists $5, $12 and $25 plans that match nothing else on the site.", action: '<span class="tag">Needs a decision</span>' },
    { sev: "info", title: "Deploys use the :latest tag", text: "CI already pushes a tag per commit. WeManageIt now redeploys by commit tag, so every release can be redeployed exactly.", action: '<span class="tag tag-ok">Handled</span>' },
    { sev: "info", title: "Unused price rules", text: "utils/gamePackages.ts is not imported and disagrees with the live tiers. Left in place; safe to delete.", action: '<span class="tag">Left as is</span>' },
    { sev: "info", title: "Unused hosting config", text: "vercel.json describes a Vercel deploy the site no longer uses.", action: '<span class="tag">Left as is</span>' },
  ];
  const files = [
    ["add", "src/content/games.json", "48 games: name, text, category, tier, image"],
    ["add", "src/content/pricing.json", "12-step RAM price ladder, 4 tier minimums"],
    ["add", "src/content/pages/home.json", "Featured game, spotlight, perks"],
    ["add", "src/content/pages/faq.json", "4 questions"],
    ["add", "src/content/pages/about.json", "Story and team"],
    ["mod", "src/app/components/Home.tsx", "reads home.json and games.json"],
    ["mod", "src/app/components/Games.tsx", "tier lists replaced by pricing.json"],
    ["mod", "src/app/components/GameDetails.tsx", "tier lists replaced by pricing.json"],
  ];
  return `<div class="page-head"><h1>Onboarding report</h1><p class="muted">What WeManageIt found when Example Hosting was connected, and the content extraction that made it editable.</p></div>
  <div class="onb">
    <section class="panel"><h2 class="panel-h">Findings <span class="muted">${findings.length}</span></h2><ul class="findings">${findings.map((f) => `<li><span class="sev sev-${f.sev}">${icon(f.sev === "warn" ? "alert" : "check")}</span><div><strong>${esc(f.title)}</strong><p>${esc(f.text)}</p></div><div class="f-act">${f.action}</div></li>`).join("")}</ul></section>
    <section class="panel"><h2 class="panel-h">${icon("sparkle")}Content extraction <span class="tag tag-ok">Merged · a41c7e2</span></h2>
      <div class="panel-pad"><p>An AI model proposed moving the site's hardcoded text, prices and catalog into content files, as merge request <strong>!1</strong> on branch <code>wmi/extract-content</code>. ${admin ? "You" : "Kyle"} reviewed the diff and the preview before merging.</p>
      <dl class="facts"><dt>Rendering check</dt><dd>66 of 66 routes rendered identically to live (simulated)</dd><dt>Prices kept</dt><dd>Two hardcoded prices that disagree with their plans were kept as overrides, so nothing changed for visitors. They appear above as drift.</dd><dt>Not touched</dt><dd>Styles, routing, tools pages, Dockerfile, CI</dd></dl>
      <h3 class="insp-sub">Files</h3><ul class="files">${files.map(([k, f, d]) => `<li><span class="fk fk-${k}">${k === "add" ? "Added" : "Changed"}</span><code>${f}</code><span class="muted">${d}</span></li>`).join("")}</ul></div></section>
  </div>`;
}

/* Connection */
function viewConnection() {
  const admin = state.role === "admin";
  const rows = [
    ["Repository", "<code>git.example.com/acme/public_website</code>"],
    ["Branch", "<code>main</code> · drafts use <code>wmi/draft-*</code> branches"],
    ["Framework", "Vite 6 + React 18 single-page app (generated by Figma Make)"],
    ["Content files", "<code>src/content/</code> · 5 files"],
    ["Image build", "Dockerfile · Node 22 build, Caddy runtime"],
    ["CI", "GitLab · build-image on main → <code>registry.example.com/acme/public_website:&lt;commit&gt;</code>"],
    ["Runs as", "Container <code>public_website</code> · port 3000 → 80"],
    ["Deploy rule", "Redeploy when CI pushes the tag for the new commit"],
    ["Previews", "Built by WeManageIt from the draft branch and served from an isolated preview origin"],
  ];
  return `<div class="page-head"><h1>Connection</h1><p class="muted">Where Example Hosting's source lives, how it builds and what runs it.</p></div>
  <div class="conn">
    <section class="panel panel-pad"><dl class="facts facts-wide">${rows.map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join("")}</dl>${admin ? '<button class="btn" id="edit-conn">Edit connection</button>' : `<p class="note">${icon("lock")}Only administrators change the connection.</p>`}</section>
    <section class="panel"><h2 class="panel-h">People</h2><div class="table-wrap"><table><thead><tr><th scope="col">Person</th><th scope="col">Role</th><th scope="col">Can</th></tr></thead><tbody>
      <tr><td>Kyle</td><td>Administrator</td><td>Edit, code, approve, publish, connect</td></tr>
      <tr><td>Example editor</td><td>Editor</td><td>Edit content and assets, request review</td></tr></tbody></table></div></section>
  </div>`;
}

/* Bindings */
function bindView() {
  $$("[data-tab]").forEach((b) => b.addEventListener("click", () => {
    if (b.getAttribute("aria-disabled") === "true") { toast("Code is available to administrators. Ask one to open this file."); return; }
    state.tab = b.dataset.tab; render();
  }));
  $$("[data-vp]").forEach((b) => b.addEventListener("click", () => { state.viewport = b.dataset.vp; render(); }));
  $("#zoom")?.addEventListener("change", (e) => { state.zoom = e.target.value; render(); $("#zoom").focus(); });
  $$("[data-pane]").forEach((b) => b.tagName === "BUTTON" && b.addEventListener("click", () => { state.pane = b.dataset.pane; if ($(".twin")) $(".twin").dataset.pane = state.pane; $$(".pane-switch button").forEach((x) => x.setAttribute("aria-pressed", x === b)); }));
  $("#sync")?.addEventListener("change", (e) => (state.sync = e.target.checked));
  $("#page-pick")?.addEventListener("change", (e) => { state.page = e.target.value; state.sel = null; render(); $("#page-pick").focus(); });
  $$(".ed-review[aria-disabled]").forEach((a) => a.addEventListener("click", (e) => e.preventDefault()));
  $$("#main [data-select]").forEach((b) => !b.closest(".inspector") && b.addEventListener("click", () => select(b.dataset.select)));
  $$("[data-ctab]").forEach((b) => b.addEventListener("click", () => { state.contentTab = b.dataset.ctab; render(); $(`[data-ctab=${b.dataset.ctab}]`).focus(); }));
  $("#gq")?.addEventListener("input", (e) => { state.gameQuery = e.target.value; render(); const el = $("#gq"); el.focus(); el.setSelectionRange(el.value.length, el.value.length); });
  $("#gt")?.addEventListener("change", (e) => { state.gameTier = e.target.value; render(); $("#gt").focus(); });
  $("#clear-f")?.addEventListener("click", () => { state.gameQuery = ""; state.gameTier = "all"; render(); });
  $$("[data-ladder]").forEach((el) => el.addEventListener("change", () => {
    const v = parseFloat(el.value);
    if (!(v > 0)) { el.value = state.draft.ladder[el.dataset.ladder].toFixed(2); toast("Enter a price above $0."); return; }
    state.draft.ladder[el.dataset.ladder] = Math.round(v * 100) / 100;
    render();
    toast(`${el.dataset.ladder} GB price updated in your draft.`);
  }));
  $("#aq")?.addEventListener("input", (e) => { state.assetQuery = e.target.value; render(); const el = $("#aq"); el.focus(); el.setSelectionRange(el.value.length, el.value.length); });
  $$("[data-pick]").forEach((b) => b.addEventListener("click", () => { state.assetSel = b.dataset.pick; render(); $(`[data-pick="${CSS.escape(b.dataset.pick)}"]`).focus(); }));
  $("#replace")?.addEventListener("change", (e) => {
    const f = e.target.files[0];
    if (!f) return;
    if (!/^image\/(png|jpeg|webp)$/.test(f.type) || f.size > 5e6) { toast("Use a PNG, JPEG or WebP image under 5 MB."); return; }
    const url = URL.createObjectURL(f);
    for (const g of Object.values(state.draft.games)) if (g.image === state.assetSel) { g.imageFile = url; g.imageName = f.name; }
    render();
    toast(`${f.name} will replace ${state.assetSel}. It previews in Draft now.`);
  });
  $("#undo-img")?.addEventListener("click", () => { for (const g of Object.values(state.draft.games)) if (g.image === state.assetSel) { g.imageFile = null; delete g.imageName; } render(); });
  $("#msg")?.addEventListener("input", (e) => (state.publish.message = e.target.value));
  $("#fail")?.addEventListener("change", (e) => (state.publish.failNext = e.target.checked));
  $("#request")?.addEventListener("click", () => { state.publish.stage = "review"; state.publish.requestedBy = "Example editor"; state.publish.message = $("#msg").value; render(); toast("Review requested. Switch to Administrator in the account menu to approve."); });
  $("#withdraw")?.addEventListener("click", () => { state.publish.stage = "draft"; state.publish.requestedBy = null; render(); });
  $("#publish")?.addEventListener("click", () => {
    const p = state.publish;
    p.message = $("#msg").value.trim() || suggestMessage(changes());
    p.sha = Math.random().toString(16).slice(2, 9);
    lastChanges = changes();
    runPublish(0);
  });
  $("#retry")?.addEventListener("click", () => runPublish(1));
  $$("[data-redeploy]").forEach((b) => b.addEventListener("click", () => {
    if (b.dataset.premap && !b.dataset.confirm) { b.dataset.confirm = "1"; b.textContent = "Redeploy anyway"; toast("84bbc79 predates content files. The editor would show content the live site no longer uses."); return; }
    toast(`Simulated: public_website would redeploy :${b.dataset.redeploy}. Content drafts are kept.`);
  }));
  $("#edit-conn")?.addEventListener("click", () => toast("Connection settings are outside this concept."));
}

/* Global chrome */
function initChrome() {
  $("#menu-btn").innerHTML = icon("menu");
  $("#bell").innerHTML = icon("bell");
  $(".i-search").outerHTML = icon("search");
  $("#area-btn").innerHTML = `${icon("globe")}<span>Websites</span>${icon("chevron", "ic-s")}`;
  $("#area-menu").innerHTML = AREAS.map(([n, d, i]) => `<button role="menuitem"${n === "Websites" ? ' aria-current="true"' : ""}>${icon(i)}<span><strong>${n}</strong><small>${d}</small></span>${n === "Websites" ? icon("check", "ic-check") : ""}</button>`).join("");
  $("#area-menu").setAttribute("role", "menu");
  const pop = (btn, menu) => {
    const close = (focus) => { menu.hidden = true; btn.setAttribute("aria-expanded", "false"); if (focus) btn.focus(); };
    btn.addEventListener("click", () => { const open = menu.hidden; menu.hidden = !open; btn.setAttribute("aria-expanded", open); if (open) menu.querySelector("button,input")?.focus(); });
    document.addEventListener("pointerdown", (e) => { if (!menu.hidden && !menu.contains(e.target) && !btn.contains(e.target)) close(); });
    menu.addEventListener("keydown", (e) => {
      if (e.key === "Escape") close(true);
      const items = $$("button", menu);
      if (items.length && ["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) {
        e.preventDefault();
        const i = items.indexOf(document.activeElement);
        items[e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : (i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length].focus();
      }
    });
    return close;
  };
  const closeArea = pop($("#area-btn"), $("#area-menu"));
  pop($("#account-btn"), $("#account-menu"));
  $$("#area-menu button").forEach((b) => b.addEventListener("click", () => { closeArea(true); if (!b.hasAttribute("aria-current")) toast("This concept covers Websites. Other areas keep their current design."); }));
  $$("[name=role]").forEach((r) => r.addEventListener("change", () => { state.role = r.value; if (state.role === "editor" && state.tab === "code") state.tab = "content"; render(); toast(r.value === "admin" ? "Viewing as Administrator." : "Viewing as Editor: Code, approvals and connection changes are locked."); }));
  $$("[name=theme]").forEach((r) => r.addEventListener("change", () => (document.documentElement.dataset.theme = r.value)));
  $("#search-btn").addEventListener("click", () => toast("Global search spans every permitted page; it is not part of this concept."));
  $("#bell").addEventListener("click", () => toast("No open alerts for Example Hosting."));
  const side = $("#side"), mb = $("#menu-btn");
  mb.addEventListener("click", () => { const open = !side.classList.contains("open"); side.classList.toggle("open", open); mb.setAttribute("aria-expanded", open); if (open) side.querySelector("a")?.focus(); });
  side.addEventListener("click", (e) => { if (e.target.closest("a")) { side.classList.remove("open"); mb.setAttribute("aria-expanded", "false"); } });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && side.classList.contains("open")) { side.classList.remove("open"); mb.setAttribute("aria-expanded", "false"); mb.focus(); } });
  window.addEventListener("hashchange", () => { render(); $("#main").scrollTop = 0; $("#main").focus({ preventScroll: true }); });
}

if (innerWidth < 760) state.viewport = "phone";
initChrome();
render();
