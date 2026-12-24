// The setup checklist: what counts as ready, what waits for what, and that
// every step of every page's list leads somewhere with its resource kept.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import SetupChecklist, {
  after,
  NothingFound,
  NotSetUp,
  setupProgress,
  stateOf,
  type SetupStep,
} from "./SetupChecklist";
import {
  aiSteps,
  backupSteps,
  costSteps,
  databaseSteps,
  environmentSteps,
  gitStackSteps,
  iacProjectSteps,
  iacSteps,
  notifySteps,
  siteSteps,
  websiteSteps,
} from "../lib/setupsteps";
import { coverage, sourceCounts } from "../modules/costs/CostBasis";
import {
  changing,
  prerequisites,
  switches,
} from "../modules/marketplace/BeforeYouConnect";
import type { Manifest } from "../modules/marketplace/types";

const no = () => {};
const states = (steps: SetupStep[]) =>
  Object.fromEntries(steps.map((s) => [s.id, s.state]));

test("a step waits for the one it needs, and unknown is never missing", () => {
  assert.equal(after("missing", "missing"), "blocked");
  assert.equal(after("missing", "done"), "done");
  assert.equal(after(true, "missing"), "missing");
  assert.equal(stateOf(null), "unknown");
  assert.equal(stateOf(false), "missing");
});

test("recommended steps do not keep a page from being ready", () => {
  const steps = environmentSteps(
    { id: "e1", name: "web-1", agent: false },
    { connected: true, metrics: null, policies: null },
    no,
  );
  assert.deepEqual(setupProgress(steps), { done: 1, total: 4, ready: true });
});

test("the lists follow the facts and keep the resource in their links", () => {
  const env = environmentSteps(
    { id: "e1", name: "web-1", agent: true },
    { connected: true, metrics: true, policies: 0 },
    no,
  );
  assert.equal(env.at(-1)!.state, "missing");
  assert.equal(env.at(-1)!.go, "#Backups?tab=policies&server=e1");
  const nothing = {
    repositories: 0,
    policies: 0,
    copied: false,
    tested: false,
    objectives: null,
    drilled: null,
  };
  assert.deepEqual(states(backupSteps(nothing)), {
    repository: "missing",
    policy: "blocked",
    run: "blocked",
    restore: "blocked",
    objective: "unknown",
    drill: "blocked",
  });
  assert.deepEqual(
    states(notifySteps({ channels: 1, routes: 1, sending: 0, sent: false })),
    { channel: "done", route: "done", send: "missing", delivered: "blocked" },
  );
  assert.deepEqual(
    states(
      databaseSteps(
        { source: "discovered", status: "found", hasLogin: false },
        { sampled: false, missing: null },
        { login: no, grants: no },
      ),
    ),
    { found: "done", login: "missing", sample: "blocked", grants: "blocked" },
  );
  assert.deepEqual(
    states(iacSteps({ images: 1, projects: 1, environments: 0, runs: 0 })),
    {
      image: "done",
      project: "done",
      environment: "missing",
      plan: "blocked",
    },
  );
});

test("every step has a Take Me There action", () => {
  const all = [
    gitStackSteps({ environments: 1, repositories: 0, stacks: 0 }, no),
    websiteSteps({ repositories: 0, environments: null }, no),
    siteSteps(
      {
        environmentId: "",
        environment: "",
        container: "",
        image: "",
        checkUrl: "",
        domains: [],
        previewEnvironmentId: "",
      },
      no,
    ),
    iacProjectSteps(
      {
        image: "tofu",
        repository: "infra",
        environments: null,
        webhook: false,
        pushPlans: false,
        mergeRequestPlans: false,
      },
      { edit: no, environment: no, plan: no },
    ),
    aiSteps(
      {
        killSwitch: false,
        canUse: true,
        cloudEnabled: 0,
        localReady: 0,
        rules: 0,
        me: { calls: 0 },
      },
      no,
    ),
    costSteps(
      { plugins: 0, manual: 0, currency: "EUR" },
      { manual: no, settings: no },
    ),
  ];
  for (const steps of all) {
    const html = renderToStaticMarkup(
      <NotSetUp title="Nothing Yet" steps={steps}>
        Words.
      </NotSetUp>,
    );
    assert.equal(html.split(">Take Me There<").length - 1, steps.length);
    assert.ok(html.includes("Not Set Up"));
    for (const s of steps)
      if (typeof s.go === "string") assert.ok(s.go.startsWith("#"));
  }
});

test("a finished list is closed, or gone on an overview", () => {
  const done: SetupStep[] = [{ id: "a", label: "A", state: "done", go: "#A" }];
  const html = renderToStaticMarkup(<SetupChecklist id="t" steps={done} />);
  assert.ok(html.includes("Every step done"));
  assert.ok(!html.includes("open="));
  assert.equal(
    renderToStaticMarkup(<SetupChecklist id="t" steps={done} hideWhenDone />),
    "",
  );
  assert.ok(
    renderToStaticMarkup(
      <NothingFound title="No Runs">Words.</NothingFound>,
    ).includes("Set Up, Nothing Found"),
  );
});

test("cost figures say what they stand on", () => {
  const eur = (amount: string) => ({ amount, currency: "EUR" });
  assert.equal(coverage({ spend: eur("0"), unattached: eur("0") }), null);
  assert.equal(coverage({ spend: eur("200"), unattached: eur("50") }), 75);
  const source = {
    id: "a",
    kind: "plugin",
    label: "A",
    state: "",
    lastRun: null,
    lastOk: null as string | null,
    error: "",
    invalid: 0,
    lines: 0,
    provider: "a",
  };
  assert.deepEqual(
    sourceCounts([
      { ...source, lastOk: "2026-01-02T00:00:00Z" },
      { ...source, lastOk: "2026-01-03T00:00:00Z", error: "refused" },
      source,
      { ...source, state: "removed" },
      { ...source, kind: "manual" },
    ]),
    {
      plugins: 3,
      failing: 1,
      unread: 1,
      newest: "2026-01-03T00:00:00Z",
    },
  );
});

test("an unconnected plugin says what to have ready and what changes", () => {
  const m = {
    connection: {
      fields: [
        { id: "url", label: "Address", type: "url", required: true },
        { id: "key", label: "API Key", type: "secret", required: true },
        { id: "allow", label: "Allow Changes", type: "boolean" },
      ],
    },
    egress: ["{url}"],
    handlers: {
      list: { file: "a", export: "list", mode: "read" },
      stop: {
        file: "a",
        export: "stop",
        mode: "write",
        label: "Stop",
        enabledBy: "allow",
      },
    },
  } as unknown as Manifest;
  assert.deepEqual(prerequisites(m), [
    "Address",
    "API Key (kept encrypted)",
    "A network path from WeManageIt to the service",
  ]);
  assert.deepEqual(changing(m), ["Stop"]);
  assert.deepEqual(switches(m), ["Allow Changes"]);
});
