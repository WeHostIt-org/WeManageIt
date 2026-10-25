// Unit tests for the pure parts of search (src/lib/search.ts): the
// palette's keyboard model and prefix modes, highlight spans in UTF-16,
// the old palette shape, and the query-text helpers. They need no server:
// `npm run test:search` (Node 22.18+ runs the TypeScript directly).
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  byteToIndex,
  clauses,
  complete,
  durationMs,
  fieldNames,
  fromLegacy,
  isLegacy,
  logsQuery,
  matchStatic,
  paletteKey,
  parseMode,
  parseSearchHash,
  searchHash,
  segments,
  serverRequest,
  step,
  tabOf,
  tabs,
  toggleClause,
  tokenAt,
  withTab,
} from "../src/lib/search.ts";

test("prefixes pick the palette's mode", () => {
  assert.deepEqual(parseMode("nginx"), { mode: "all", term: "nginx" });
  assert.deepEqual(parseMode(">restart"), {
    mode: "commands",
    term: "restart",
  });
  assert.deepEqual(parseMode("# backups"), { mode: "pages", term: "backups" });
  assert.deepEqual(parseMode("?agent setup"), {
    mode: "docs",
    term: "agent setup",
  });
  assert.deepEqual(parseMode("  @alice"), { mode: "people", term: "alice" });
  assert.deepEqual(parseMode(">"), { mode: "commands", term: "" });
  // Only the server answers everything and people; the rest are local.
  assert.equal(serverRequest("all", "web"), "/search?q=web");
  assert.equal(serverRequest("people", "al"), "/search?q=al&kinds=user,group");
  assert.equal(serverRequest("commands", "restart"), null);
  assert.equal(serverRequest("pages", "back"), null);
  assert.equal(serverRequest("docs", "back"), null);
  assert.equal(serverRequest("all", ""), null);
  assert.equal(serverRequest("all", "x".repeat(201)), null);
  // A structured query passes straight through.
  assert.equal(
    serverRequest("all", "type:container state:exited"),
    "/search?q=type%3Acontainer%20state%3Aexited",
  );
});

test("the palette's keyboard model", () => {
  const k = (key, mods = {}) => ({ key, ...mods });
  assert.equal(paletteKey(k("ArrowDown"), false, false), "next");
  assert.equal(paletteKey(k("ArrowUp"), false, true), "previous");
  assert.equal(paletteKey(k("Enter"), false, true), "open");
  assert.equal(paletteKey(k("Enter"), false, false), null);
  assert.equal(
    paletteKey(k("Enter", { ctrlKey: true }), false, false),
    "search",
  );
  assert.equal(
    paletteKey(k("Enter", { metaKey: true }), false, true),
    "search",
  );
  assert.equal(paletteKey(k("Tab"), false, true), "actions");
  // Without a result Tab moves focus as usual.
  assert.equal(paletteKey(k("Tab"), false, false), null);
  assert.equal(paletteKey(k("Tab"), true, true), null);
  assert.equal(paletteKey(k("Tab", { shiftKey: true }), true, true), "back");
  assert.equal(paletteKey(k("ArrowLeft"), true, true), "back");
  assert.equal(paletteKey(k("ArrowLeft"), false, true), null);
  assert.equal(paletteKey(k("Escape"), true, true), "back");
  assert.equal(paletteKey(k("Escape"), false, true), "close");
  assert.equal(paletteKey(k("a"), false, true), null);
  // Moving wraps at both ends and starts from nothing selected.
  assert.equal(step(-1, 3, 1), 0);
  assert.equal(step(-1, 3, -1), 2);
  assert.equal(step(2, 3, 1), 0);
  assert.equal(step(0, 3, -1), 2);
  assert.equal(step(0, 0, 1), -1);
});

test("highlights are UTF-16 spans", () => {
  assert.deepEqual(segments("web-01", [[0, 3]]), [
    { text: "web", mark: true },
    { text: "-01", mark: false },
  ]);
  // An emoji is two UTF-16 code units; the span after it counts both.
  const name = "🐳 nginx";
  assert.equal(name.length, 8);
  assert.deepEqual(segments(name, [[3, 8]]), [
    { text: "🐳 ", mark: false },
    { text: "nginx", mark: true },
  ]);
  // Overlapping and unsorted spans merge; out-of-range ones are clamped.
  assert.deepEqual(
    segments("abcdef", [
      [4, 99],
      [1, 3],
      [2, 4],
    ]),
    [
      { text: "a", mark: false },
      { text: "bcdef", mark: true },
    ],
  );
  assert.deepEqual(
    segments("abc", [
      [2, 2],
      [5, 9],
    ]),
    [{ text: "abc", mark: false }],
  );
  assert.deepEqual(segments("abc"), [{ text: "abc", mark: false }]);
  assert.deepEqual(segments("", [[0, 1]]), [{ text: "", mark: false }]);
});

test("the old palette shape becomes groups", () => {
  const old = {
    results: [
      { kind: "environment", id: "e1", name: "web-01", context: "docker" },
      {
        kind: "container",
        id: "c1",
        name: "redis-cache",
        context: "production",
        detail: "redis:7 · running",
        environmentId: "e1",
      },
      {
        kind: "service",
        id: "s1/cache",
        name: "cache",
        context: "shop",
        detail: "redis:7",
        stackId: "s1",
      },
      {
        kind: "container",
        id: "c2",
        name: "nginx",
        context: "",
        environmentId: "e1",
      },
    ],
    truncated: false,
    unreachable: [],
  };
  assert.ok(isLegacy(old));
  assert.ok(!isLegacy({ groups: [], commands: [], rebuilding: false }));
  const r = fromLegacy(old);
  assert.deepEqual(
    r.groups.map((g) => [g.type, g.label, g.hits.length]),
    [
      ["server", "Servers", 1],
      ["container", "Containers", 2],
      ["service", "Stack services", 1],
    ],
  );
  const c = r.groups[1].hits[0];
  assert.deepEqual(c.nav, { environmentId: "e1", container: "redis-cache" });
  assert.deepEqual(c.context, [{ type: "", id: "", name: "production" }]);
  assert.equal(c.detail, "redis:7 · running");
  assert.deepEqual(r.groups[1].hits[1].context, []);
  assert.deepEqual(r.groups[2].hits[0].nav, { stackId: "s1" });
  assert.equal(r.rebuilding, true);
  assert.deepEqual(r.commands, []);
});

test("static matches respect roles and modes", () => {
  const index = {
    pages: [
      {
        page: "Backups",
        area: "Backup & recovery",
        keywords: ["restore"],
        admin: true,
      },
      { page: "Monitors", area: "Status", keywords: ["uptime"], admin: false },
      {
        page: "Kubernetes",
        area: "Infrastructure",
        keywords: [],
        admin: false,
      },
    ],
    settings: [{ title: "Mail server", keywords: ["smtp"], admin: true }],
    docs: [
      {
        slug: "backups",
        doc: "Backups",
        title: "Restoring a backup",
        anchor: "restoring-a-backup",
        level: 2,
      },
    ],
  };
  const names = (list) => list.map((m) => m.page ?? m.title);
  assert.deepEqual(
    names(matchStatic(index, "restor", "all", { admin: true })),
    ["Backups", "Restoring a backup"],
  );
  assert.deepEqual(
    names(matchStatic(index, "restor", "all", { admin: false })),
    ["Restoring a backup"],
  );
  assert.deepEqual(
    names(matchStatic(index, "smtp", "pages", { admin: true })),
    ["Mail server"],
  );
  assert.deepEqual(
    names(matchStatic(index, "smtp", "pages", { admin: false })),
    [],
  );
  assert.deepEqual(
    names(matchStatic(index, "restor", "docs", { admin: true })),
    ["Restoring a backup"],
  );
  assert.deepEqual(
    matchStatic(index, "restore", "commands", { admin: true }),
    [],
  );
  assert.deepEqual(matchStatic(index, "uptime", "people", { admin: true }), []);
  // Pages the person cannot open now are left out.
  assert.deepEqual(
    names(
      matchStatic(index, "kub", "pages", {
        admin: false,
        allowed: ["Monitors"],
      }),
    ),
    [],
  );
});

test("facets and tabs edit the query text", () => {
  assert.equal(toggleClause("nginx", "type", "server"), "nginx type:server");
  assert.equal(toggleClause("nginx type:server", "type", "server"), "nginx");
  assert.equal(toggleClause("", "server", "web 01"), 'server:"web 01"');
  assert.equal(toggleClause('a server:"web 01" b', "server", "web 01"), "a b");
  assert.deepEqual(clauses('server:"web 01" server:db -server:x', "server"), [
    "web 01",
    "db",
    "x",
  ]);
  assert.equal(tabOf("nginx").id, "resources");
  assert.equal(tabOf("in:logs level:error").id, "logs");
  assert.equal(tabOf("in:incidents").id, "alerts");
  const logs = tabs.find((t) => t.id === "logs");
  const alerts = tabs.find((t) => t.id === "alerts");
  assert.equal(withTab("level:error in:audit", logs), "in:logs level:error");
  assert.equal(withTab("x", alerts), "in:alerts in:incidents x");
  assert.equal(withTab("in:logs x", tabs[0]), "x");
  assert.equal(
    logsQuery({ type: "container", id: "c", name: "redis" }, [
      { type: "server", id: "e", name: "web 01" },
    ]),
    'in:logs server:"web 01" container:redis',
  );
  assert.equal(
    logsQuery({ type: "server", id: "e", name: "db-02" }),
    "in:logs server:db-02",
  );
});

test("autocomplete reads the token at the caret", () => {
  assert.deepEqual(tokenAt("type:con", 8), {
    start: 5,
    end: 8,
    field: "type",
    prefix: "con",
  });
  assert.deepEqual(tokenAt("nginx ser", 9), {
    start: 6,
    end: 9,
    prefix: "ser",
  });
  assert.deepEqual(tokenAt('a -server:"we', 13), {
    start: 10,
    end: 13,
    field: "server",
    prefix: "we",
  });
  const t = tokenAt("nginx ser", 9);
  assert.deepEqual(complete("nginx ser", t, "server"), {
    q: "nginx server:",
    caret: 13,
  });
  const v = tokenAt("server:we", 9);
  assert.deepEqual(complete("server:we", v, "web 01"), {
    q: 'server:"web 01" ',
    caret: 16,
  });
});

test("byte offsets, durations and links", () => {
  assert.equal(byteToIndex("abc", 2), 2);
  // é is two bytes; 🐳 is four bytes and two UTF-16 units.
  assert.equal(byteToIndex("é x", 3), 2);
  assert.equal(byteToIndex("🐳 x", 5), 3);
  assert.equal(byteToIndex("abc", 99), 3);
  assert.equal(durationMs("15m0s"), 900000);
  assert.equal(durationMs("1h30m0s"), 5400000);
  assert.equal(durationMs("500ms"), 500);
  const s = { q: 'in:logs "refused"', from: "-24h", to: "" };
  assert.equal(searchHash(s), "#Search?q=in%3Alogs+%22refused%22&from=-24h");
  assert.deepEqual(parseSearchHash(searchHash(s)), s);
  assert.deepEqual(parseSearchHash("#Overview"), { q: "", from: "", to: "" });
  assert.equal(searchHash({}), "#Search");
});

test("field names survive a type sent without fields", () => {
  // A fresh Core's types endpoint once sent "fields": null for types with
  // none of their own, and the query bar blanked the Search page.
  const names = fieldNames({
    common: [{ name: "name", kind: "text", label: "Name" }],
    types: [
      { name: "user", label: "Users", icon: "", fields: null, source: "core" },
      { name: "site", label: "Sites", icon: "", source: "core" },
      {
        name: "container",
        label: "Containers",
        icon: "",
        fields: [{ name: "image", kind: "keyword", label: "Image" }],
        source: "core",
      },
    ],
    sources: ["entities"],
  });
  assert.deepEqual([...names.keys()], ["in", "type", "name", "image"]);
  assert.equal(names.get("image"), "Image");
  assert.deepEqual([...fieldNames(null).keys()], ["in", "type"]);
});
