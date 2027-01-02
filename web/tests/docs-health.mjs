// Checks docs health (scripts/docs-health.mjs): the documents as they are
// pass, and each kind of mistake is found. `npm run test:docs-health`; it
// needs no browser or server.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  apiIndex,
  apiRoutes,
  appLinks,
  check,
  checklist,
  countLines,
  links,
  report,
  scan,
  settingsPaths,
  tableCounts,
  tableInventory,
  tables,
} from "../scripts/docs-health.mjs";

const repo = path.join(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
  "..",
);

test("the documents are healthy", async () => {
  const problems = await check();
  assert.deepEqual(
    problems.map((p) => `${p.file}:${p.line} ${p.message}`),
    [],
  );
});

test("headings get the Wiki's ids, and fenced code is not read", () => {
  const page = scan(
    [
      "# Title",
      "## Data & Recovery",
      "## Notes",
      "## Notes",
      "```sh",
      "# not a heading [x](missing.md)",
      "```",
      '<a id="kept"></a>',
      "after",
    ].join("\n"),
  );
  assert.deepEqual(
    [...page.anchors],
    ["title", "data--recovery", "notes", "notes-1", "kept"],
  );
  assert.ok(!page.text.some((l) => l.text.includes("missing.md")));
  assert.equal(page.text.at(-1).line, 9);
});

test("links, pictures and linked pictures are read, code is not", () => {
  assert.deepEqual(
    links("See [a](A.md#b), ![p](img/p.png) and `[no](NO.md)`.").map((l) => [
      l.target,
      l.image,
    ]),
    [
      ["A.md#b", false],
      ["img/p.png", true],
    ],
  );
  assert.ok(
    links("[![shot](shot.png)](B.md)").some((l) => l.target === "B.md"),
  );
});

test("rows that do not fit their table are found", () => {
  const found = (markdown) => tables(scan(markdown).text).map((t) => t.line);
  const head = "| A | B |\n| --- | --- |\n";
  assert.deepEqual(found(head + "| 1 | 2 |\n| `a\\|b` | 2 |\n"), []);
  assert.deepEqual(found(head + "| 1 | 2 | 3 |\n| 1 |\n"), [3, 4]);
  assert.deepEqual(found(head + "\nText\n| 1 | 2 |\n"), [5]);
  assert.deepEqual(found("```\n| 1 |\n```\n"), []);
});

test("API routes are matched against the contract", () => {
  const known = apiIndex({
    paths: {
      "/api/costs": { get: {} },
      "/api/costs/{id}": { get: {}, delete: {} },
      "/api/costs/{id}/lines.csv": { get: {} },
      "/api/backup-snapshots": { get: {} },
    },
  });
  const verdicts = (line) =>
    apiRoutes(line).map((r) => known(r.route, r.method));
  assert.deepEqual(verdicts("`GET /api/costs`, `/api/costs/{id}`"), ["", ""]);
  assert.deepEqual(verdicts("`GET|PUT /api/costs/<cost ID>`"), ["", "method"]);
  assert.deepEqual(verdicts("`/api/backup-*` and `/api/costs/…`"), ["", ""]);
  assert.deepEqual(verdicts("`POST /api/cost`"), ["missing"]);
  assert.deepEqual(verdicts("`https://panel.example.com/api/client`"), []);
});

test("page links and Settings paths are read", () => {
  assert.deepEqual(appLinks("Open `#observe/explore?q=1`."), [
    "observe/explore",
  ]);
  assert.deepEqual(settingsPaths("Under **Settings → Security → Teleport**."), [
    ["Security", "Teleport"],
  ]);
});

test("the checklist's mistakes are found", () => {
  const found = [];
  const counts = checklist(
    [
      "## Summary",
      "| Area | Implemented | Remaining |",
      "| Platform | 1 | 0 |",
      "| **Total** | **9** | **9** |",
      "## Implemented",
      "### Platform",
      "#### Search",
      "- [x] WMI-0001 — One.",
      "- [x] WMI-0001 — Again.",
      "- [ ] WMI-0002 — Not ticked.",
      "- [x] No id.",
      "- [x] WMI-0009 — Retired.",
      "## Remaining",
      "### Platform",
      "- [ ] WMI-0003 — Three.",
      "## Retired IDs",
      "| WMI-0009 | WMI-0001 |",
    ].join("\n"),
    (_check, _file, line, message) => found.push(`${line} ${message}`),
  );
  assert.deepEqual(found, [
    "3 Counts are not written here: npm run docs:health prints them",
    "4 Counts are not written here: npm run docs:health prints them",
    "9 WMI-0001 is already on line 8",
    "10 WMI-0002 is under Implemented and not ticked",
    "11 An item starts with its id, as in WMI-0001 — Sentence.",
    "12 WMI-0009 is retired: use a new id",
    "7 Search links no document",
  ]);
  assert.deepEqual([...counts], [["Platform", [3, 2]]]);
  assert.deepEqual(countLines(new Map([...counts, ["Status", [10, 1]]])), [
    "Feature checklist  Implemented  Remaining",
    "Platform                     3          2",
    "Status                      10          1",
    "Total                       13          3",
  ]);
});

test("table counts written into the tenancy document are refused", () => {
  const lines = (markdown) => {
    const found = [];
    tableInventory(markdown, (_c, _f, line) => found.push(line));
    return found;
  };
  for (const bad of [
    "A full Core creates 859 tables in its schema.",
    "Work adds sixty-three tenant-owned tables.",
    "| Tenant-owned | 575 | What a customer creates. |",
    "| Tenant-owned | What a customer creates. | 575 |",
    "**Platform-global (112):** settings",
  ])
    assert.deepEqual(lines("## Table inventory\n\n" + bad), [3], bad);
  for (const fine of [
    "## Table inventory\n| Platform-global | No tenant. |\n**Tenant-owned:** a",
    "## Adoption\nTransactions of 50 tables, in 0.6 s.\n| Requests | 60 | a minute |",
  ])
    assert.deepEqual(lines(fine), []);
});

test("tables are counted from the registry, a later list winning", () => {
  const registry = [
    "const platformTables = `\na b\n`",
    "const sharedTables = `c`",
    "const tenantTables = `d e f`",
    "const pendingTables = `g\nh`",
    'var notAdopted = map[string]string{\n\t"f":  "Why.",\n\t"i": "Why.",\n}',
  ].join("\n");
  assert.deepEqual(Object.fromEntries(tableCounts(registry)), {
    "Platform-global": 2,
    "Shared-readable": 1,
    "Tenant-owned": 2,
    Pending: 2,
    "Not adopted yet": 2,
    Total: 9,
  });
  assert.throws(() => tableCounts(""), /platformTables/);
});

test("counts written by hand are refused wherever they are put back", () => {
  const lines = (markdown) => {
    const found = [];
    checklist(markdown, (_c, _f, line) => found.push(line));
    return found;
  };
  assert.deepEqual(
    lines("## Summary\n\nIn all, 1,863 items are built.\n"),
    [3],
  );
  assert.deepEqual(
    lines("| Area | Built |\n| --- | ---: |\n| **Total** | **1,863** |\n"),
    [3],
  );
  // Tables of ids are not counts.
  assert.deepEqual(
    lines("## Retired IDs\n\n| WMI-0009 | WMI-0001 |\n| --- | --- |\n"),
    [],
  );
});

test("broken places, routes and links in the app's own documents are found", async () => {
  const catalog = JSON.parse(
    fs.readFileSync(
      path.join(repo, "web/src/modules/wiki/catalog-spec.json"),
      "utf8",
    ),
  );
  const first = catalog.sections[0].entries;
  catalog.sections[0].entries = [
    ...first.filter((e) => e.file !== "SEARCH.md" && e.file !== "TLS.md"),
    { file: "NO-SUCH.md", label: "None" },
    { ...first[1], pages: ["No such page"] },
  ];
  const openapi = JSON.parse(
    fs.readFileSync(path.join(repo, "docs/openapi.json"), "utf8"),
  );
  for (const p of Object.keys(openapi.paths))
    if (p.startsWith("/api/costs")) delete openapi.paths[p];
  const found = (await check({ catalog, openapi })).map((p) => p.message);
  for (const message of [
    "NO-SUCH.md is listed and does not exist",
    `${first[1].file} is listed twice`,
    `${first[1].file} names a page that does not exist: No such page`,
    "/api/costs is not in the API contract",
    "The right costs.manage names /api/costs*, which does not exist",
  ])
    assert.ok(found.includes(message), message);
});

test("the report is in GitLab's Code Quality format", () => {
  const [entry] = report([
    { check: "API routes", file: "docs/API.md", line: 7, message: "gone" },
  ]);
  assert.equal(entry.description, "API routes: gone");
  assert.equal(entry.check_name, "docs-health/api-routes");
  assert.equal(entry.severity, "major");
  assert.match(entry.fingerprint, /^[0-9a-f]{64}$/);
  assert.deepEqual(entry.location, {
    path: "docs/API.md",
    lines: { begin: 7 },
  });
});
