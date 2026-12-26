import { assert, test } from "../modules/observe/lib/testing";
import {
  areaFavourites,
  containerItem,
  detailItem,
  entryAvailable,
  entryHref,
  entryKind,
  entryShown,
  paletteFavourites,
  entryTitle,
  groupEntries,
  isView,
  pageOfKey,
  placeAt,
  reorder,
  safeHref,
  serverItem,
  siteItem,
  sshItem,
  stackItem,
  starLabel,
  starMessage,
  starrable,
  type QuickAccessEntry,
  type QuickAccessList,
} from "./quickaccess";
import { pageSection, sectionCatalogue, type SectionView } from "./sections";
import { pageAreas, type Page } from "./workspaces";

const entry = (
  id: string,
  pageKey: string,
  position: number,
  more: Partial<QuickAccessEntry> = {},
): QuickAccessEntry => ({
  id,
  kind: "page",
  pageKey,
  position,
  createdAt: "2026-12-09T10:00:00Z",
  ...more,
});
const list = (...items: QuickAccessEntry[]): QuickAccessList => ({
  items,
  limit: 100,
  recent: 5,
});
const none: SectionView = { hidden: [], sidebarCollapsed: false, locks: {} };
const all = Object.keys(pageAreas) as Page[];

test("every workspace page can be starred, by its Sections key", () => {
  const keys = new Set(
    sectionCatalogue().flatMap((e) => e.pages.map((p) => p.key)),
  );
  for (const p of all) {
    if (!starrable(p)) continue;
    const key = pageSection(p);
    assert.ok(keys.has(key), `${p} (${key}) is not in Sections`);
    assert.equal(pageOfKey(key), p);
  }
  assert.ok(!starrable("Settings") && !starrable("Plugin"));
  assert.equal(pageOfKey("observe/nowhere"), undefined);
});

test("a starred item is a favourite, and other pinned links are views", () => {
  const items = [
    stackItem("k1"),
    serverItem("s1"),
    sshItem("h1"),
    containerItem("s1", "shop web/1"),
    siteItem("w1"),
    detailItem({
      kind: "workload",
      environment: "c1",
      namespace: "shop",
      workloadKind: "deployments",
      name: "web",
      tab: "pods",
    })!,
  ];
  for (const i of items) {
    assert.ok(safeHref(i.href), i.href);
    assert.ok(!isView({ kind: "view", href: i.href }), i.href);
    const e = entry("a", pageSection(i.page), 0, {
      kind: "view",
      href: i.href,
      label: "web",
    });
    assert.equal(entryKind(e), "Favourite");
    assert.equal(entryHref(e), i.href);
  }
  assert.equal(stackItem("k1").href, "#stack/k1/overview");
  // A row's star and its page's star are one entry, on any tab.
  assert.deepEqual(
    detailItem({ kind: "stack", stack: "k1", tab: "logs" }),
    stackItem("k1"),
  );
  for (const href of [
    "#observe/explore?queries=x",
    "#container/s1/web/logs",
    "#Compose%20stacks?state=running",
  ])
    assert.ok(isView({ kind: "view", href }), href);
  assert.ok(!isView({ kind: "page" }));
});

test("only in-app links are opened", () => {
  for (const ok of ["#Servers", "#observe/explore?q=up", "/files/"])
    assert.ok(safeHref(ok), ok);
  for (const bad of [
    undefined,
    "",
    "https://evil.example",
    "//evil.example",
    "javascript:alert(1)",
    "JAVASCRIPT:alert(1)",
    "/\\evil",
    "#a b",
    "Servers",
  ])
    assert.ok(!safeHref(bad), String(bad));
  assert.equal(
    entryHref(
      entry("v", "observe/explore", 0, {
        kind: "view",
        href: "javascript:alert(1)",
      }),
    ),
    undefined,
  );
  assert.equal(
    entryHref(entry("p", "observe/alert-rules", 0)),
    "#observe/rules",
  );
  assert.equal(entryHref(entry("p", "infrastructure/servers", 0)), "#Servers");
});

test("names come from the label or the page's title", () => {
  assert.equal(entryTitle(entry("a", "observe/alert-rules", 0)), "Alert Rules");
  assert.equal(
    entryTitle(entry("a", "observe/alert-rules", 0, { label: "Rules" })),
    "Rules",
  );
  assert.equal(entryTitle(entry("a", "gone/page", 0)), "gone/page");
});

test("a star beats a personal hide; Always Hidden beats a star", () => {
  const e = entry("a", "observe/explore", 0);
  const own: SectionView = { ...none, hidden: ["observe", "observe/explore"] };
  assert.ok(entryShown(own, e), "own hiding hid a favourite");
  const locked: SectionView = {
    ...none,
    locks: { observe: { mode: "hidden", source: "instance" } },
  };
  assert.ok(!entryShown(locked, e), "Always Hidden workspace");
  assert.ok(
    !entryShown(
      {
        ...none,
        locks: { "observe/explore": { mode: "hidden", source: "group" } },
      },
      e,
    ),
    "Always Hidden page",
  );
  assert.ok(!entryShown(none, { ...e, hiddenByAdmin: true }), "Core's mark");
  // Hidden entries are left out of the menu, never removed from the list.
  const l = list(e, entry("b", "infrastructure/servers", 0));
  assert.deepEqual(
    groupEntries(l, locked, all).map((g) => g.title),
    ["Infrastructure"],
  );
  assert.equal(l.items.length, 2);
});

test("unavailable: a retired key, a page not offered, or a bad link", () => {
  const offered: Page[] = ["Servers", "Explore"];
  assert.ok(entryAvailable(entry("a", "infrastructure/servers", 0), offered));
  assert.ok(!entryAvailable(entry("a", "infrastructure/old-page", 0), offered));
  assert.ok(!entryAvailable(entry("a", "observe/alert-rules", 0), offered));
  assert.ok(
    !entryAvailable(
      entry("v", "observe/explore", 0, { kind: "view", href: "//x" }),
      offered,
    ),
  );
});

test("groups follow the workspace order, then the person's order", () => {
  const l = list(
    entry("e", "observe/explore", 0),
    entry("r", "observe/alert-rules", 1),
    entry("c", "infrastructure/containers", 1),
    entry("s", "infrastructure/servers", 0),
    entry("d", "dashboard/dashboard", 0, { label: "Operator Home" }),
  );
  const groups = groupEntries(l, none, all);
  assert.deepEqual(
    groups.map((g) => [g.title, g.entries.map((x) => x.entry.id)]),
    [
      ["Dashboard", ["d"]],
      ["Infrastructure", ["s", "c"]],
      ["Observe", ["e", "r"]],
    ],
  );
  // Search matches the name, the page and the workspace.
  assert.deepEqual(
    groupEntries(l, none, all, "operator").flatMap((g) =>
      g.entries.map((x) => x.entry.id),
    ),
    ["d"],
  );
  assert.deepEqual(
    groupEntries(l, none, all, "OBSERVE").flatMap((g) =>
      g.entries.map((x) => x.entry.id),
    ),
    ["e", "r"],
  );
  assert.deepEqual(groupEntries(l, none, all, "zzz"), []);
});

test("the sidebar block, the menu and the palette share one Sections rule", () => {
  const l = list(
    entry("s", "infrastructure/servers", 0),
    entry("c", "infrastructure/containers", 1),
    entry("x", "infrastructure/retired-page", 2),
    entry("e", "observe/explore", 0),
    entry("v", "observe/explore", 1, {
      kind: "view",
      href: "#observe/explore?queries=%5B%5D",
      label: "Core Latency",
    }),
  );
  const ids = (xs: { entry: QuickAccessEntry }[]) => xs.map((x) => x.entry.id);
  // Only that workspace's favourites, in the person's order; a retired
  // key stays, marked unavailable.
  const infra = areaFavourites(l, none, all, "Infrastructure");
  assert.deepEqual(ids(infra), ["s", "c", "x"]);
  assert.deepEqual(
    infra.map((x) => x.available),
    [true, true, false],
  );
  assert.deepEqual(areaFavourites(l, none, all, "Automation"), []);
  // The person hid Observe themselves: the block and the palette keep it.
  const own: SectionView = { ...none, hidden: ["observe"] };
  assert.deepEqual(ids(areaFavourites(l, own, all, "Observe")), ["e", "v"]);
  assert.deepEqual(
    paletteFavourites(l, own, all).map((e) => e.id),
    ["s", "c", "e", "v"],
  );
  // Their administrator set it Always Hidden: gone from all three.
  const locked: SectionView = {
    ...none,
    locks: { observe: { mode: "hidden", source: "instance" } },
  };
  assert.deepEqual(areaFavourites(l, locked, all, "Observe"), []);
  assert.deepEqual(
    paletteFavourites(l, locked, all).map((e) => e.id),
    ["s", "c"],
  );
  assert.deepEqual(
    groupEntries(l, locked, all).map((g) => g.title),
    ["Infrastructure"],
  );
  // The palette lists only entries that open, matching what was typed.
  assert.deepEqual(
    paletteFavourites(l, none, all, "latency").map((e) => e.id),
    ["v"],
  );
  assert.equal(entryKind(l.items[4]), "Pinned View");
  assert.equal(entryKind(l.items[0]), "Favourite");
});

test("reordering moves within a workspace only", () => {
  const l = list(
    entry("s", "infrastructure/servers", 0),
    entry("c", "infrastructure/containers", 1),
    entry("i", "infrastructure/images", 2),
    entry("e", "observe/explore", 0),
  );
  const pos = (items: QuickAccessEntry[] | null) =>
    Object.fromEntries((items ?? []).map((e) => [e.id, e.position]));
  assert.deepEqual(pos(reorder(l, "c", -1)), { s: 1, c: 0, i: 2, e: 0 });
  assert.deepEqual(pos(reorder(l, "c", 1)), { s: 0, c: 2, i: 1, e: 0 });
  assert.equal(reorder(l, "s", -1), null);
  assert.equal(reorder(l, "i", 1), null);
  assert.equal(reorder(l, "e", 1), null);
  assert.deepEqual(pos(placeAt(l, "i", 0)), { s: 1, c: 2, i: 0, e: 0 });
  assert.deepEqual(pos(placeAt(l, "s", 9)), { s: 2, c: 0, i: 1, e: 0 });
});

test("the star's name states its action", () => {
  assert.equal(starLabel("Servers", false), "Add Servers to Quick Access");
  assert.equal(starLabel("Servers", true), "Remove Servers from Quick Access");
  assert.equal(
    starMessage("Alert rules", true),
    "Added Alert Rules to Quick Access",
  );
});
