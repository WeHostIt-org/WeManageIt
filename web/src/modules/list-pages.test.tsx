// What the pages show for each state of their reads: no zero and no "create
// your first" before a successful answer, an error with Retry, and the last
// good data kept after a failure. tests/list-states.mjs clicks through the
// same pages in a browser.
import { renderToStaticMarkup } from "react-dom/server";
import type { ReactElement } from "react";
import { assert, test } from "./observe/lib/testing";
import type { Environment, Settings, User } from "../lib/api";
import { pageCache } from "../lib/pagecache";
import { fakeAPI, readOf, type Answer } from "../lib/liststate-testing";
import Overview from "./resources/Overview";
import GitIntegration from "./git/GitIntegration";
import Containers from "./containers/Containers";
import { FindingResults } from "./vulnerabilities/Vulnerabilities";
import {
  marketEntries,
  MarketGate,
  UpdatesPending,
} from "./marketplace/Marketplace";
import { DigestView } from "./secreports/SecurityReports";
import type { Installed, Market, Offer } from "./marketplace/types";

// Overview reads its recent pages from the browser's storage.
(globalThis as { localStorage?: unknown }).localStorage ??= {
  getItem: () => null,
  setItem: () => {},
  removeItem: () => {},
};

const user = { id: "u1", username: "ada", role: "admin" } as User;
const server = {
  id: "s1",
  name: "edge",
  endpoint: "agent://s1",
  tags: [],
  kind: "docker",
} as unknown as Environment;
const nothing = () => {};

// visit shows a page after its reads were answered: each step is a set of
// answers, read one after the other.
let person = 0;
async function visit(page: () => ReactElement, ...steps: Answer[]) {
  const c = pageCache();
  c.setScope("person" + ++person);
  for (const step of steps as Record<string, Answer>[]) {
    const api = fakeAPI(step);
    for (const path of Object.keys(step)) await c.reload(path);
    api.restore();
  }
  return renderToStaticMarkup(page());
}

const overview = (environments: Environment[] = []) => (
  <Overview
    user={user}
    environments={environments}
    health={{}}
    failures={{}}
    checks={{}}
    refreshing={false}
    refreshSeconds={15}
    onRefresh={nothing}
    onAttention={nothing}
    onEnvironment={nothing}
    onVisit={nothing}
    onConnect={nothing}
  />
);
const tile = (html: string, label: string) =>
  new RegExp(`<dt>${label}</dt><dd><strong>([^<]*)</strong>`).exec(html)?.[1];

test("Operations Overview counts no environments before they are read", async () => {
  const out = await visit(overview);
  assert.equal(tile(out, "Environments"), "…");
  assert.equal(tile(out, "Workloads"), "…");
  assert.match(out, /Loading environments…/);
  assert.doesNotMatch(out, /No environments yet|Every Fleet Starts/);
});

test("Operations Overview says there are none once Core said so", async () => {
  const out = await visit(overview, { "/environments": [] });
  assert.equal(tile(out, "Environments"), "0");
  assert.match(out, /No environments yet/);
  assert.match(out, /Every Fleet Starts with One/);
});

test("Operations Overview shows a failed read with Retry, not a zero", async () => {
  const out = await visit(overview, { "/environments": new Error("Down") });
  assert.equal(tile(out, "Environments"), "Unknown");
  assert.match(out, /Down[\s\S]*Retry/);
  assert.doesNotMatch(out, /No environments yet|Every Fleet Starts/);
});

test("Operations Overview keeps its last attention list when a read fails", async () => {
  const attention = {
    items: [
      {
        source: "alerts",
        id: "a1",
        level: "critical",
        title: "Disk almost full",
        detail: "",
        reason: "Critical",
        page: "Alerts",
        at: "2026-01-01T00:00:00Z",
      },
    ],
    unavailable: [],
    generatedAt: "2026-01-01T00:00:00Z",
  };
  const out = await visit(
    () => overview([server]),
    { "/attention": attention },
    { "/attention": new Error("Down") },
  );
  assert.equal(tile(out, "Environments"), "1");
  assert.equal(tile(out, "Needs Attention"), "1");
  assert.match(out, /Disk almost full/);
  assert.match(out, /Showing the last good data, as of /);
  assert.match(out, /Retry/);
});

const git = () => <GitIntegration environments={[server]} />;
const repo = {
  id: "r1",
  name: "services",
  url: "https://git.example.org/team/services.git",
  provider: "generic",
  accountId: "a1",
  branch: "main",
  commit: "",
  lastCommit: "",
};

test("Git Repositories invites a first repository only after an empty answer", async () => {
  const pending = await visit(git);
  assert.match(pending, /Loading repositories…/);
  assert.match(pending, /Repositories \(…\)/);
  assert.doesNotMatch(pending, /Connect Your First Repository/);
  const empty = await visit(git, { "/git/repositories": [] });
  assert.match(empty, /Connect Your First Repository/);
  assert.match(empty, /Repositories \(0\)/);
});

test("Git Repositories shows an error with Retry, and keeps what it had", async () => {
  const failed = await visit(git, { "/git/repositories": new Error("Down") });
  assert.match(failed, /Down[\s\S]*Retry/);
  assert.doesNotMatch(failed, /Connect Your First Repository/);
  const stale = await visit(
    git,
    { "/git/repositories": [repo] },
    { "/git/repositories": new Error("Down") },
  );
  assert.match(stale, /<h2>services<\/h2>/);
  assert.match(stale, /Showing the last good data/);
  // The accounts have not been read: the repository is not called public.
  assert.doesNotMatch(stale, /Public access/);
});

const containers = (environments = [server]) => (
  <Containers
    environments={environments}
    selected={environments[0]?.id ?? ""}
    onSelect={nothing}
    user={user}
    settings={{ allowContainerRemoval: true } as Settings}
    onTerminal={nothing}
    search=""
    onSearch={nothing}
    scoped
  />
);
const containersPath =
  "/environments/s1/containers/page?q=&state=all&sort=name&order=asc&limit=50&offset=0";
const containerPage = {
  items: [
    {
      Id: "c1",
      Names: ["/web"],
      Image: "nginx",
      State: "running",
      Status: "Up",
      Ports: [],
      Labels: {},
    },
  ],
  total: 1,
  offset: 0,
  limit: 50,
  states: { running: 1, exited: 2 },
};

test("a Server's Containers count nothing before the answer", async () => {
  const out = await visit(() => containers());
  assert.match(out, /Loading containers…/);
  assert.match(out, /Containers not counted yet/);
  assert.doesNotMatch(out, /0 of 0|\(0\)|Room for Something New/);
});

test("a Server's Containers take header and footer counts from one answer", async () => {
  const out = await visit(() => containers(), {
    [containersPath]: containerPage,
  });
  assert.match(out, /All states \(3\)/);
  assert.match(out, /1 of 3 containers/);
  const empty = await visit(() => containers(), {
    [containersPath]: { ...containerPage, items: [], total: 0, states: {} },
  });
  assert.match(empty, /Room for Something New/);
  assert.match(empty, /0 of 0 containers/);
});

test("a Server's Containers keep their rows when a refresh fails", async () => {
  const out = await visit(
    () => containers(),
    { [containersPath]: containerPage },
    { [containersPath]: new Error("Engine down") },
  );
  assert.match(out, /Engine down/);
  assert.match(out, /Showing the last good data/);
  assert.match(out, /<strong>web<\/strong>/);
  const failed = await visit(() => containers(), {
    [containersPath]: new Error("Engine down"),
  });
  assert.match(failed, /Engine Unavailable/);
  assert.match(failed, /Retry/);
  assert.doesNotMatch(failed, /0 of 0/);
});

test("Containers asks before saying no environment is connected", async () => {
  assert.doesNotMatch(
    await visit(() => containers([])),
    /Connect an Environment First/,
  );
  assert.match(
    await visit(() => containers([]), { "/environments": [] }),
    /Connect an Environment First/,
  );
});

test("Findings shows pending rows, keeps results, and empties only on an answer", () => {
  const html = (snap: Parameters<typeof readOf>[0]) =>
    renderToStaticMarkup(
      <FindingResults read={readOf(snap) as never} empty={<p>No Findings</p>}>
        <p>CVE-1</p>
      </FindingResults>,
    );
  const page = { items: [{}], total: 1 },
    none = { items: [], total: 0 };
  assert.match(html({ loading: true }), /Loading findings…[\s\S]*Priority/);
  assert.doesNotMatch(html({ loading: true }), /No Findings|CVE-1/);
  const next = html({ data: page, loading: true, kept: true });
  assert.match(next, /aria-busy="true"/);
  assert.match(next, /Updating…[\s\S]*CVE-1/);
  assert.match(html({ data: none }), /No Findings/);
  assert.doesNotMatch(
    html({ data: none, loading: true, kept: true }),
    /No Findings/,
  );
  assert.match(html({ error: new Error("Down") }), /Down[\s\S]*Retry/);
  assert.match(html({ data: page, error: new Error("Down") }), /CVE-1/);
});

const plugin = {
  id: "example.mail",
  version: "1.0.0",
  manifest: { id: "example.mail", name: "Mail", version: "1.0.0" },
} as unknown as Installed;
const gate = (
  view: Parameters<typeof MarketGate>[0]["view"],
  market: Parameters<typeof readOf<Market>>[0],
  installed: Parameters<typeof readOf<Installed[]>>[0],
) =>
  renderToStaticMarkup(
    <MarketGate
      view={view}
      market={readOf(market)}
      installed={readOf(installed)}
    >
      <p>the view</p>
    </MarketGate>,
  );

test("the Marketplace's Installed and Updates do not wait for the catalogue", () => {
  const down = { error: new Error("Catalogue down") };
  for (const view of ["installed", "updates"] as const) {
    assert.match(gate(view, {}, { data: [plugin] }), /the view/);
    assert.match(gate(view, down, { data: [plugin] }), /the view/);
    assert.match(gate(view, {}, { data: [] }), /the view/);
    assert.doesNotMatch(gate(view, {}, {}), /the view/);
  }
  assert.doesNotMatch(gate("discover", {}, { data: [plugin] }), /the view/);
  const failed = gate("discover", down, { data: [plugin] });
  assert.match(failed, /Catalogue down[\s\S]*Retry/);
  assert.doesNotMatch(failed, /Loading the Marketplace/);
});

test("Updates lists what is installed while the catalogue is read or down", () => {
  const html = (market: Parameters<typeof readOf<Market>>[0]) =>
    renderToStaticMarkup(
      <UpdatesPending market={readOf(market)} installed={[plugin]} />,
    );
  assert.match(html({}), /Checking the catalogs for updates…[\s\S]*Mail/);
  const failed = html({ error: new Error("Catalogue down") });
  assert.match(failed, /Retry[\s\S]*Updates could not be checked[\s\S]*Mail/);
  assert.doesNotMatch(failed, /Up to Date/);
});

test("installed plugins are listed without offers, and joined with them", () => {
  assert.deepEqual(marketEntries(undefined, [plugin]), [
    { installed: plugin, manifest: plugin.manifest, update: false },
  ]);
  const offer = {
    manifest: { ...plugin.manifest, version: "1.1.0" },
  } as Offer;
  assert.equal(marketEntries([offer], [plugin])[0].update, true);
  assert.equal(marketEntries([offer])[0].installed, undefined);
});

test("the security digest says how long it has been building, then offers Retry", () => {
  const html = (read: object) =>
    renderToStaticMarkup(
      <DigestView read={{ startedAt: 0, ...readOf(), ...read } as never} />,
    );
  const building = html({
    ...readOf({ loading: true }),
    startedAt: Date.now() - 12_000,
  });
  assert.match(building, /role="timer">12 seconds/);
  assert.match(building, /stops waiting after 60 seconds/);
  const failed = html(readOf({ error: new Error("No answer") }));
  assert.match(failed, /No answer[\s\S]*Retry/);
  assert.doesNotMatch(failed, /role="timer"/);
});
