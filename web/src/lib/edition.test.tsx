import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { Brand } from "../components/ui";
import { EditionAbout, NotIncludedPage } from "../components/Edition";
import {
  detailServed,
  editionFromStatus,
  editionHome,
  editionPages,
  fullEdition,
  pageModules,
  pageServed,
  setEdition,
  settingsViewer,
  type Edition,
} from "./edition";
import { visibleCategories } from "./settings-catalog";
import { adminPages, pageAreas, type Page } from "./workspaces";
import { leftOut } from "../modules/status/MonitorEditor";

declare const require: (id: string) => any;

// Core's own lists (internal/edition/edition.go), so the web and Core
// agree on which modules each edition serves.
const goSource: string = (() => {
  const fs = require("node:fs"),
    path = require("node:path"),
    cwd: string = require("node:process").cwd();
  return fs.readFileSync(
    path.join(cwd, "..", "internal", "edition", "edition.go"),
    "utf8",
  );
})();
const strings = (block: string) =>
  [...block.matchAll(/"([a-z0-9]+)"/g)].map((m) => m[1]);
const goList = (name: string) =>
  strings(
    new RegExp(`var ${name} = \\[\\]string\\{([^}]*)\\}`).exec(goSource)![1],
  );
const goModules = goList("Modules"),
  goPlatform = goList("Platform");
// What GET /api/auth/status reports for a standalone edition.
function status(id: string): Edition {
  const name = {
    status: "Status",
    observe: "Observe",
    vulnerabilities: "Vulnerabilities",
    backup: "Backup",
  }[id]!;
  const m = new RegExp(
    `\\t${name}: \\{"(\\w+)", "\\w+", \\[\\]string\\{([^}]*)\\}\\}`,
  ).exec(goSource)!;
  return editionFromStatus({
    edition: id,
    product: m[1],
    family: "WeManageIt",
    modules: [...new Set([...goPlatform, ...strings(m[2])])].sort(),
  });
}
const monitorIt = status("status"),
  observeIt = status("observe"),
  secureIt = status("vulnerabilities"),
  recoverIt = status("backup");

// Every page, as the sidebar would list it (the sidebar holds a subset).
const allPages = Object.keys(pageAreas).map((p) => [p as Page] as [Page]);
const shown = (e: Edition) => editionPages(e, allPages).map(([p]) => p);

test("a Core that names no edition, or the full one, is the full WeManageIt", () => {
  assert.equal(editionFromStatus(undefined), fullEdition);
  assert.equal(editionFromStatus({}), fullEdition);
  assert.equal(
    editionFromStatus({
      edition: "full",
      product: "WeManageIt",
      modules: ["auth"],
    }),
    fullEdition,
  );
});

test("each edition's name comes from Core", () => {
  assert.deepEqual(
    [monitorIt, observeIt, secureIt, recoverIt].map((e) => e.product),
    ["WeMonitorIt", "WeObserveIt", "WeSecureIt", "WeRecoverIt"],
  );
});

test("every page names a module Core knows", () => {
  for (const [page, m] of Object.entries(pageModules))
    assert.ok(m === null || goModules.includes(m), `${page}: ${m}`);
});

test("the full edition shows every page, in the same list", () => {
  assert.equal(editionPages(fullEdition, allPages), allPages);
  assert.ok(Object.keys(pageAreas).every((p) => pageServed(fullEdition, p)));
  assert.ok(detailServed(fullEdition, "container"));
});

test("WeMonitorIt's sidebar keeps monitors, status pages and the platform", () => {
  const pages = shown(monitorIt);
  for (const p of [
    "Monitors",
    "Status pages",
    "Maintenance",
    "Vantage points",
    "Executions",
    "Notifications overview",
    "Identity & access",
    "Servers",
  ])
    assert.ok(pages.includes(p as Page), p);
  for (const p of [
    "Overview",
    "Search",
    "Containers",
    "Dashboard",
    "Workspace home",
    "Flows",
    "Shares",
    "Sites",
    "Kubernetes",
    "Vulnerabilities",
    "Explore",
  ])
    assert.ok(!pages.includes(p as Page), p);
  assert.ok(!detailServed(monitorIt, "container"));
});

test("WeObserveIt keeps dashboards and Observe", () => {
  const pages = shown(observeIt);
  for (const p of [
    "Dashboard",
    "Manage dashboards",
    "Explore",
    "Metrics browser",
    "Logs browser",
    "Traces",
    "Alert rules",
    "Data sources",
  ])
    assert.ok(pages.includes(p as Page), p);
  assert.ok(!pages.includes("Monitors"));
});

test("WeSecureIt keeps scanning, software, registries and approvals", () => {
  const pages = shown(secureIt);
  for (const p of [
    "Vulnerabilities",
    "Software",
    "Servers",
    "Registries",
    "Approvals",
    "Containers",
  ])
    assert.ok(pages.includes(p as Page), p);
  assert.ok(!pages.includes("Compliance"));
});

test("WeRecoverIt keeps backups, servers and schedules", () => {
  const pages = shown(recoverIt);
  for (const p of ["Backups", "Servers", "Schedules", "Procedures"])
    assert.ok(pages.includes(p as Page), p);
  assert.ok(!pages.includes("Dashboard"));
});

test("workspace pages never show in a standalone app", () => {
  for (const e of [monitorIt, observeIt, secureIt, recoverIt])
    for (const p of [
      "Workspace home",
      "Folders",
      "Trash",
      "Workspace settings",
    ])
      assert.ok(!pageServed(e, p), `${e.product}: ${p}`);
});

test("each app opens on its own home, one its person may open", () => {
  const isAdmin = (p: Page) => adminPages.includes(p);
  assert.equal(editionHome(fullEdition, false, isAdmin), "Overview");
  assert.equal(editionHome(monitorIt, true, isAdmin), "Monitors");
  assert.equal(editionHome(observeIt, true, isAdmin), "Dashboard");
  assert.equal(editionHome(secureIt, false, isAdmin), "Vulnerabilities");
  assert.equal(editionHome(recoverIt, true, isAdmin), "Backups");
  // Backups is for administrators; everyone else starts on Servers.
  assert.equal(editionHome(recoverIt, false, isAdmin), "Servers");
});

// The server renderer puts a preload hint before an image; it is not markup.
const html = (el: React.ReactElement) =>
  renderToStaticMarkup(el).replace(/^<link rel="preload"[^>]*>/, "");

test("the full edition's wordmark has the icon and no family line", () => {
  setEdition(fullEdition);
  assert.equal(
    html(<Brand />),
    '<div class="brand"><img class="brand-mark" src="/icons/favicon.svg" alt="" width="24" height="24"/><span>We<span class="brand-manage">Manage</span><span class="brand-it">It</span></span></div>',
  );
  assert.equal(html(<EditionAbout />), "");
});

test("a standalone app's wordmark shows its name and its family", () => {
  setEdition(monitorIt);
  const out = html(<Brand />);
  assert.match(
    out,
    /We<span class="brand-manage">Monitor<\/span><span class="brand-it">It<\/span>/,
  );
  assert.match(out, /<small class="brand-family">Part Of WeManageIt<\/small>/);
  assert.match(out, /class="brand brand-wide"/);
  assert.match(out, /<img class="brand-mark"[^>]* alt=""/);
  setEdition(secureIt);
  assert.match(html(<Brand />), /^<div class="brand">/);
  setEdition(fullEdition);
});

test("the About card names the app and the way to the full product", () => {
  setEdition(secureIt);
  const out = html(<EditionAbout />);
  assert.match(out, /WeSecureIt Is Part Of WeManageIt/);
  assert.match(out, /vulnerability and software features/);
  assert.match(out, /Read The Upgrade Guide/);
  setEdition(fullEdition);
});

test("a page the app leaves out shows Not Included, with a way home", () => {
  const out = html(
    <NotIncludedPage
      edition={monitorIt}
      title="Containers"
      homeLabel="Go To Monitors"
      onHome={() => {}}
    />,
  );
  assert.match(out, /Not Included In WeMonitorIt/);
  assert.match(out, /Containers is part of the full WeManageIt/);
  assert.match(out, /Read The Upgrade Guide/);
  assert.match(out, /Go To Monitors/);
});

test("Settings adds About and drops what a standalone app does not run", () => {
  const full = visibleCategories(settingsViewer(fullEdition, true));
  assert.deepEqual(full, visibleCategories({ admin: true }));
  assert.ok(!full.some((c) => c.slug === "about"));
  const mine = visibleCategories(settingsViewer(monitorIt, true));
  const slugs = mine.map((c) => c.slug);
  assert.ok(slugs.includes("about"));
  assert.ok(!slugs.includes("flows") && !slugs.includes("search"));
  const general = mine.find((c) => c.slug === "general")!;
  assert.deepEqual(
    general.cards.map((c) => c.id),
    ["workspace", "datetime-defaults", "onboarding"],
  );
  assert.equal(general.elsewhere.length, 0);
  // Everyone sees About in a standalone app.
  assert.ok(
    visibleCategories(settingsViewer(monitorIt, false)).some(
      (c) => c.slug === "about",
    ),
  );
});

test("the monitor types left out read as a sentence", () => {
  assert.equal(
    leftOut(["stack", "kubernetes", "swarm"]),
    "Stack, Kubernetes and Swarm",
  );
  assert.equal(leftOut(["swarm"]), "Swarm");
});
