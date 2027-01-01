import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { changeAnnotations } from "../observe/inventory";
import { ChangeMarkersToggle } from "../observe/Related";
import {
  ChangeFilters,
  ChangeTable,
  HiddenNote,
  SettingsForm,
} from "./RecentChanges";
import { RelatedList, relatedNotes } from "./WhatChanged";
import {
  alertObject,
  areas,
  changesHref,
  filtersFrom,
  incidentObjects,
  joinPages,
  noFilters,
  objectHref,
  relatedPath,
  timelinePath,
  type Change,
  type ChangePage,
} from "./timeline";

const S = "11111111-1111-4111-8111-111111111111";
const change = (over: Partial<Change> = {}): Change => ({
  id: "ledger:1",
  at: "2026-12-01T10:00:00Z",
  source: "ledger",
  area: "deployments",
  action: "compose.deploy",
  summary: "Compose deployed: shop",
  objects: [{ kind: "stack", id: S, name: "shop" }],
  actor: "ada",
  state: "succeeded",
  ...over,
});
const page = (over: Partial<ChangePage> = {}): ChangePage => ({
  changes: [change()],
  hidden: 0,
  next: "",
  from: "",
  to: "",
  ...over,
});

test("filters survive the page's address, and unknown ones are dropped", () => {
  const f = {
    areas: ["firewall", "secrets"],
    server: S,
    actor: "ada",
    q: "rule",
    hours: "168",
    workspace: "security-access",
  };
  assert.deepEqual(filtersFrom(changesHref(f)), f);
  assert.equal(changesHref(), "#Recent%20changes");
  assert.deepEqual(
    filtersFrom("#Recent%20changes?areas=nope&hours=5"),
    noFilters,
  );
});

test("a workspace asks for its own areas of changes", () => {
  const f = filtersFrom("#Recent%20changes?workspace=security-access"),
    asked = (g: typeof f) =>
      new URLSearchParams(timelinePath(g, 0).split("?")[1]).get("areas");
  assert.equal(asked(f), "firewall,secrets,access");
  assert.equal(asked({ ...f, areas: ["secrets"] }), "secrets");
  assert.equal(asked(noFilters), null);
  // Another workspace's area, or a workspace without any, is dropped.
  assert.deepEqual(
    filtersFrom("#Recent%20changes?workspace=backup-recovery&areas=cloud")
      .areas,
    [],
  );
  assert.deepEqual(filtersFrom("#Recent%20changes?workspace=docs"), noFilters);
  const out = renderToStaticMarkup(
    <ChangeFilters filters={f} servers={[]} onChange={() => {}} />,
  );
  assert.match(out, /Secrets/);
  assert.doesNotMatch(out, /Deployments/);
  // Every workspace's changes name theirs.
  const table = renderToStaticMarkup(
    <ChangeTable changes={[change({ area: "backups" })]} everywhere />,
  );
  assert.match(table, /Workspace[\s\S]*Backup &amp; Recovery/);
});

test("a page asks for its time and the one before it by its cursor", () => {
  const now = Date.parse("2026-12-02T00:00:00Z");
  const q = new URLSearchParams(
    timelinePath({ ...noFilters, areas: ["cloud"] }, now, "c1").split("?")[1],
  );
  assert.equal(q.get("from"), "2026-12-01T00:00:00.000Z");
  assert.equal(q.get("areas"), "cloud");
  assert.equal(q.get("before"), "c1");
});

test("earlier pages add up without repeating a change", () => {
  const all = joinPages(
    page({ hidden: 2, next: "c1" }),
    page({ changes: [change(), change({ id: "audit:2" })], hidden: 1 }),
  );
  assert.deepEqual(
    all.changes.map((c) => c.id),
    ["ledger:1", "audit:2"],
  );
  assert.equal(all.hidden, 3);
  assert.equal(all.next, "");
});

test("alerts and incidents name what they are about", () => {
  assert.equal(
    alertObject({
      type: "container_state",
      environmentId: S,
      resourceKind: "container",
      resourceId: S + "/web",
    }),
    `container:${S}/web`,
  );
  assert.equal(
    alertObject({
      type: "server_unreachable",
      environmentId: S,
      resourceKind: "environment",
      resourceId: S,
    }),
    "server:" + S,
  );
  assert.equal(alertObject({ type: "incident" }), "");
  assert.equal(
    alertObject({ type: "cost_budget", resourceKind: "budget", resourceId: S }),
    "",
  );
  assert.deepEqual(
    incidentObjects([
      { kind: "stack", id: S },
      { kind: "stack", id: S },
      { kind: "server", id: "x", assetId: "a1" },
      { kind: "environment", id: S },
    ]),
    ["stack:" + S, "asset:a1", "server:" + S],
  );
  assert.equal(
    relatedPath(["stack:1", "asset:2"], ""),
    "/changes/related?object=stack%3A1&object=asset%3A2",
  );
});

test("the list links what a change touched and its execution", () => {
  const out = renderToStaticMarkup(
    <ChangeTable
      changes={[
        change({ jobId: "j1", state: "failed" }),
        change({
          id: "audit:2",
          area: "secrets",
          summary: "Secret rotated",
          objects: null,
          actor: "",
          state: "",
        }),
      ]}
    />,
  );
  assert.match(out, new RegExp(`href="#stack/${S}/overview">shop</a>`));
  assert.match(out, /href="#Executions\?job=j1"/);
  assert.match(out, /Failed/);
  assert.match(out, /Secret rotated/);
  assert.match(out, />System</);
  assert.equal(objectHref({ kind: "repository", id: S, name: "x" }), undefined);
});

test("hidden changes are a number and nothing more", () => {
  assert.equal(renderToStaticMarkup(<HiddenNote hidden={0} />), "");
  assert.match(
    renderToStaticMarkup(<HiddenNote hidden={1} />),
    /1 more change you do not have permission to see/,
  );
});

test("every filter has a label", () => {
  const out = renderToStaticMarkup(
    <ChangeFilters filters={noFilters} servers={[]} onChange={() => {}} />,
  );
  for (const label of ["Search", "Time", "Server", "Who"])
    assert.match(out, new RegExp(`<label[^>]*>[^]*?${label}`));
  for (const [, label] of areas) assert.ok(out.includes(label), label);
});

test("what changed says why each is near and never names a cause", () => {
  const out = renderToStaticMarkup(
    <RelatedList
      changes={[
        {
          ...change({ state: "failed" }),
          distance: 1,
          minutesBefore: 12,
          why: "1 step away on the service map, 12 minutes before",
        },
      ]}
    />,
  );
  assert.match(out, /1 step away on the service map, 12 minutes before/);
  assert.match(out, /Failed/);
  assert.doesNotMatch(out, /cause/i);
  const notes = relatedNotes({
    at: "",
    minutes: 120,
    changes: [],
    hidden: 2,
    others: 0,
    mapped: false,
    truncated: true,
  });
  assert.equal(notes.length, 3);
  assert.match(notes[1], /^2 more near it/);
});

test("the settings ask how many only when notifications list changes", () => {
  const form = (notify: boolean) =>
    renderToStaticMarkup(
      <SettingsForm
        saved={{ lookbackMinutes: 90, depth: 2, notify, notifyCount: 3 }}
        onClose={() => {}}
      />,
    );
  assert.match(form(false), /value="90"/);
  assert.doesNotMatch(form(false), /How Many/);
  assert.match(form(true), /How Many/);
});

test("chart markers leave out deploys, which are marked already", () => {
  const frame = {
    fields: [
      { name: "time", values: [1, 2] },
      { name: "timeEnd", values: [null, 3] },
      { name: "title", values: ["Compose deployed", "Container restarted"] },
      { name: "text", values: ["", "succeeded"] },
      { name: "tags", values: ["changes,deployments", "changes,restarts"] },
    ],
  };
  const marks = changeAnnotations([
    frame as unknown as Parameters<typeof changeAnnotations>[0][number],
  ]);
  assert.equal(marks.length, 1);
  assert.equal(marks[0].title, "Container restarted");
  assert.deepEqual(marks[0].tags, ["change", "restarts"]);
  assert.match(
    renderToStaticMarkup(
      <ChangeMarkersToggle on error="Down" onChange={() => {}} />,
    ),
    /checked=""[^]*Mark All Changes[^]*Changes could not be read: Down/,
  );
});
