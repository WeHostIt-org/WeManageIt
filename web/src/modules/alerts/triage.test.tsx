// Alert triage: filters and their address, the critical count, grouping and
// the bell's exact numbers.
import { renderToStaticMarkup } from "react-dom/server";
import { isValidElement, type ReactElement, type ReactNode } from "react";
import { assert, test } from "../observe/lib/testing";
import type { User } from "../../lib/api";
import { pageCache } from "../../lib/pagecache";
import { fakeAPI, type Answer } from "../../lib/liststate-testing";
import { readGrouping, saveGrouping } from "../../lib/grouping";
import { emptyView, sectionView, setSectionView } from "../../lib/sections";
import { toggled } from "../../components/Grouped";
import {
  badgeText,
  bellName,
  inboxPath,
  readPath,
  typeName,
  unreadText,
} from "../notify/myModel";
import { EventGroups, eventsPath } from "../notify/Events";
import {
  groupQuery,
  groupsQuery,
  none,
  parse as parseLine,
} from "../jobs/filters";
import { GroupTable, sectionOf, type JobGroupPage } from "../jobs/RunGroups";
import { AlertGroupRows, AlertList, LevelCounts } from "./AlertList";
import {
  alertsHref,
  filtersFrom,
  groupPath,
  noFilters,
  onlyLevel,
  triagePath,
  type AlertFilters,
  type AlertGroup,
  type AlertTriage,
} from "./triageModel";
import type { Alert } from "./types";

// A browser's storage, since tests run in Node.
const stored = new Map<string, string>();
Object.defineProperty(globalThis, "localStorage", {
  configurable: true,
  value: {
    getItem: (k: string) => stored.get(k) ?? null,
    setItem: (k: string, v: string) => void stored.set(k, v),
    removeItem: (k: string) => void stored.delete(k),
  },
});

// And its window, for the event that says the saved choices changed.
Object.defineProperty(globalThis, "window", {
  configurable: true,
  value: Object.assign(new EventTarget(), { localStorage }),
});

const user = { id: "u1", username: "ada", role: "operator" } as User;

const alert = (id: number, patch: Partial<Alert> = {}): Alert => ({
  id,
  type: "container_state",
  level: "critical",
  environmentId: "s1",
  environment: "edge",
  resourceKind: "container",
  resourceName: "web",
  title: "web stopped",
  message: "",
  startedAt: "2026-12-01T08:00:00Z",
  resolvedAt: null,
  deliveries: [],
  ...patch,
});
const group = (patch: Partial<AlertGroup> = {}): AlertGroup => ({
  key: "g1",
  count: 6,
  open: 6,
  earlier: 0,
  firstAt: "2026-12-01T08:00:00Z",
  lastAt: "2026-12-03T09:00:00Z",
  alert: alert(1),
  ...patch,
});
const page = (patch: Partial<AlertTriage> = {}): AlertTriage => ({
  grouped: true,
  groups: [group()],
  alerts: [],
  total: 1,
  matching: 6,
  limit: 50,
  offset: 0,
  counts: { open: 148, critical: 6, warning: 142, info: 0 },
  servers: [
    { kind: "environment", id: "s1", name: "edge", environment: "", count: 6 },
  ],
  resources: [
    { kind: "stack", id: "st1", name: "shop", environment: "edge", count: 2 },
  ],
  workspaces: [
    { id: "infrastructure", count: 6 },
    { id: "observe", count: 142 },
  ],
  ...patch,
});

// visit shows a page once its reads were answered.
let person = 0;
async function visit(
  show: () => ReactElement,
  answers: Record<string, Answer> = {},
) {
  const c = pageCache();
  c.setScope("triage" + ++person);
  const api = fakeAPI(answers);
  for (const path of Object.keys(answers)) await c.reload(path);
  api.restore();
  return renderToStaticMarkup(show());
}
async function at<T>(hash: string, fn: () => Promise<T>) {
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    value: { hash },
  });
  try {
    return await fn();
  } finally {
    delete (globalThis as { location?: unknown }).location;
  }
}

// buttonsOf finds the buttons a component drew, to press them.
type Button = ReactElement<{
  onClick: () => void;
  "aria-pressed"?: boolean;
  children?: ReactNode;
}>;
function buttonsOf(node: ReactNode): Button[] {
  if (Array.isArray(node)) return node.flatMap(buttonsOf);
  if (!isValidElement<{ children?: ReactNode }>(node)) return [];
  if (node.type === "button") return [node as Button];
  return buttonsOf(node.props.children);
}

test("pressing the critical count asks for exactly the critical alerts", () => {
  const filters: AlertFilters = {
    ...noFilters,
    environment: "s1",
    state: "all",
  };
  const asked: AlertFilters[] = [];
  const draw = (f: AlertFilters) =>
    LevelCounts({
      counts: page().counts,
      filters: f,
      onFilters: (next) => asked.push(next),
    });
  const critical = buttonsOf(draw(filters))[0];
  assert.match(renderToStaticMarkup(critical), /6 critical/);
  assert.equal(critical.props["aria-pressed"], false);
  critical.props.onClick();
  // Open and critical, under the other filters: what the count counted.
  assert.deepEqual(asked[0], {
    ...filters,
    state: "open",
    level: "critical",
  });
  assert.equal(
    triagePath(asked[0], false),
    "/alerts/triage?level=critical&environment=s1&grouped=false",
  );
  assert.equal(alertsHref(asked[0]), "#Alerts?level=critical&environment=s1");
  // Pressed, it says so and goes back to every severity.
  const again = buttonsOf(draw(asked[0]))[0];
  assert.equal(again.props["aria-pressed"], true);
  again.props.onClick();
  assert.equal(asked[1].level, "");
});

test("the critical link lists as many alerts as it counts", async () => {
  const rows = [1, 2, 3].map((id) => alert(id, { title: "Critical " + id }));
  setSectionView({ ...emptyView, grouped: { alerts: false } });
  const out = await at("#Alerts?level=critical", () =>
    visit(() => <AlertList user={user} />, {
      "/alerts/triage?level=critical&grouped=false": page({
        grouped: false,
        groups: [],
        alerts: rows,
        total: 3,
        matching: 3,
        counts: { open: 40, critical: 3, warning: 37, info: 0 },
      }),
    }),
  );
  setSectionView(emptyView);
  assert.equal(out.match(/<strong>Critical \d<\/strong>/g)?.length, 3);
  assert.match(out, /aria-pressed="true"[^>]*>.*?3 critical/);
  assert.match(out, /<option value="critical" selected="">Critical/);
});

test("filters round-trip through the address, and nonsense is dropped", () => {
  const f: AlertFilters = {
    state: "all",
    level: "warning,critical",
    environment: "s1",
    resource: "stack:st1",
    q: "disk & 90%",
    workspace: "infrastructure",
  };
  assert.deepEqual(filtersFrom(alertsHref(f)), f);
  assert.deepEqual(filtersFrom("#Alerts"), noFilters);
  assert.deepEqual(
    filtersFrom("#Alerts?level=loud&state=x&workspace=nowhere"),
    noFilters,
  );
  assert.equal(alertsHref(noFilters), "#Alerts");
  assert.equal(triagePath(noFilters, true), "/alerts/triage");
  assert.equal(
    triagePath({ ...noFilters, q: " web " }, true, 50),
    "/alerts/triage?q=web&offset=50",
  );
  // An opened group lists its resolved alerts too, under the same filters.
  assert.equal(
    groupPath(onlyLevel(noFilters, "critical"), "g1"),
    "/alerts/triage?state=all&level=critical&group=g1",
  );
});

test("each person's grouping choice is saved to their account, per list", async () => {
  stored.clear();
  setSectionView({ ...emptyView, hidden: ["observe"] });
  const sent: unknown[] = [];
  const usual = globalThis.fetch;
  globalThis.fetch = (async (_: unknown, init?: RequestInit) => {
    sent.push(JSON.parse(String(init?.body)));
    return new Response("{}", { status: 500 });
  }) as typeof fetch;
  saveGrouping("alerts", "u1", false);
  await new Promise((r) => setTimeout(r, 20));
  globalThis.fetch = usual;
  assert.deepEqual(sent, [
    {
      hidden: ["observe"],
      sidebarCollapsed: false,
      grouped: { alerts: false },
    },
  ]);
  assert.equal(readGrouping(sectionView(), "alerts", "u1", true), false);
  assert.equal(readGrouping(sectionView(), "events", "u1", true), true);
  // The save failed: this browser still has it for that person only.
  assert.equal(readGrouping(emptyView, "alerts", "u1", true), false);
  assert.equal(readGrouping(emptyView, "alerts", "u2", true), true);
  // The account's choice wins over this browser's copy.
  const account = { ...emptyView, grouped: { alerts: true } };
  assert.equal(readGrouping(account, "alerts", "u1", false), true);
  stored.clear();
  setSectionView(emptyView);
});

test("Alerts groups by default, and asks for a flat list once switched off", async () => {
  stored.clear();
  const answers = {
    "/alerts/triage": page(),
    "/alerts/triage?grouped=false": page({
      grouped: false,
      groups: [],
      alerts: [alert(9, { title: "flat row" })],
    }),
  };
  const grouped = await visit(() => <AlertList user={user} />, answers);
  assert.match(
    grouped,
    /aria-expanded="false"[\s\S]*web stopped[\s\S]*6 alerts/,
  );
  assert.match(grouped, /Last [\s\S]*First /);
  assert.match(grouped, /148 open/);
  assert.match(grouped, /6 alerts in 1 group/);
  assert.match(grouped, /shop \(stack on edge\)/);
  assert.match(grouped, /type="checkbox" checked=""\/>Group Repeats/);
  setSectionView({ ...emptyView, grouped: { alerts: false } });
  const flat = await visit(() => <AlertList user={user} />, answers);
  setSectionView(emptyView);
  assert.match(flat, /flat row/);
  assert.doesNotMatch(flat, /aria-expanded/);
});

test("Alerts says there are none only after an answer, and why", async () => {
  const none = page({ groups: [], total: 0, matching: 0 });
  const list = () => <AlertList user={user} />;
  const pending = await visit(list);
  assert.match(pending, /Loading alerts…/);
  assert.doesNotMatch(pending, /All Clear|0 open/);
  assert.match(await visit(list, { "/alerts/triage": none }), /All Clear/);
  const failed = await visit(list, { "/alerts/triage": new Error("Down") });
  assert.match(failed, /Down[\s\S]*Retry/);
  assert.doesNotMatch(failed, /All Clear/);
  const filtered = await at("#Alerts?q=nope", () =>
    visit(list, { "/alerts/triage?q=nope": none }),
  );
  assert.match(filtered, /No Alerts Match[\s\S]*Clear Filters/);
});

test("a group opens to its alerts; a lone alert is a plain row", async () => {
  const rows = (g: AlertGroup, open: boolean) => () => (
    <table>
      <AlertGroupRows
        group={g}
        filters={noFilters}
        open={open}
        onToggle={() => {}}
        operator
        busy={false}
        onResolve={() => {}}
      />
    </table>
  );
  const answers = {
    [groupPath(noFilters, "g1")]: page({
      grouped: false,
      groups: [],
      alerts: [
        alert(1, { title: "now" }),
        alert(2, { title: "before", resolvedAt: "2026-12-01T09:00:00Z" }),
      ],
      total: 2,
    }),
  };
  const g = group({ count: 1, open: 1, earlier: 1 });
  const opened = await visit(rows(g, true), answers);
  assert.match(opened, /aria-expanded="true"/);
  assert.match(opened, /1 alert, 1 earlier/);
  assert.match(opened, /now[\s\S]*before[\s\S]*resolved/);
  assert.doesNotMatch(await visit(rows(g, false), answers), /before/);
  const lone = await visit(rows(group({ count: 1, open: 1 }), false));
  assert.doesNotMatch(lone, /aria-expanded/);
  assert.match(lone, /Resolve/);
  const open = toggled(new Set(["a"]), "b");
  assert.deepEqual([...open], ["a", "b"]);
  assert.deepEqual([...toggled(open, "a")], ["b"]);
});

test("the bell's name and panel say the same exact number; its badge may cap", () => {
  const inbox = { unread: 1205, attention: 3 };
  assert.equal(badgeText(inbox.unread), "99+");
  assert.equal(badgeText(99), "99");
  const exact = unreadText(inbox);
  assert.equal(exact, `${(1205).toLocaleString()} unread, 3 need attention`);
  assert.equal(bellName(inbox, false), "Notifications: " + exact);
  assert.equal(
    bellName({ unread: 2, attention: 1 }, true),
    "Notifications: 2 unread, 1 needs attention, muted",
  );
  assert.equal(
    bellName({ unread: 0, attention: 0 }, false),
    "Notifications: 0 unread",
  );
  // Not read yet is not zero.
  assert.equal(bellName(null, false), "Notifications");
});

test("the inbox asks Core for its filters and for what needs attention", () => {
  const f = { level: "critical", type: "alert.backup_run" } as const;
  assert.equal(
    inboxPath("unread", f, 20, true),
    "/notifications?level=critical&type=alert.backup_run&attention=true&tab=unread&limit=20",
  );
  assert.equal(
    inboxPath("all", { level: "", type: "" }, 20),
    "/notifications?tab=all&limit=20",
  );
  assert.equal(
    readPath({ level: "", type: "" }, false),
    "/notifications/read?attention=false",
  );
  assert.equal(readPath({ level: "", type: "" }), "/notifications/read");
  assert.equal(typeName("alert.backup_run"), "Backup run");
  assert.equal(typeName("other"), "Other");
});

test("Events shows each group with its count and first time", async () => {
  const event = {
    id: 7,
    type: "alert.backup_run",
    source: "Core",
    severity: "critical",
    action: "trigger",
    title: "Backup failed",
    receivedAt: "2026-12-03T09:00:00Z",
    subject: {},
  };
  const out = await visit(
    () => <EventGroups type="" source="" level="critical" />,
    {
      [eventsPath("event-groups", { severity: "critical", offset: 0 })]: {
        groups: [
          {
            key: "k",
            count: 12,
            firstAt: "2026-12-01T09:00:00Z",
            lastAt: event.receivedAt,
            latest: event,
          },
        ],
        total: 1,
        matching: 12,
        limit: 50,
        offset: 0,
        counts: { "7": { routes: 2, sent: 1 } },
      },
    },
  );
  assert.match(
    out,
    /aria-expanded="false"[\s\S]*Backup failed[\s\S]*12 events/,
  );
  assert.match(out, /First seen/);
});

test("Executions keep current failures apart from past ones", () => {
  const job = (label: string, state: string) =>
    ({
      id: label,
      sequence: 1,
      kind: "stack.deploy",
      resource: "stack:s",
      label,
      actor: "ada",
      state,
      createdAt: "2026-12-03T09:00:00Z",
      startedAt: null,
      finishedAt: null,
    }) as JobGroupPage["groups"][number]["latest"];
  const g = (label: string, current: boolean, failed: number) => ({
    key: label,
    current,
    runs: 5,
    failed,
    unresolved: failed,
    firstAt: "2026-12-01T09:00:00Z",
    lastAt: "2026-12-03T09:00:00Z",
    failedAt: null,
    latest: job(label, current ? "failed" : "succeeded"),
  });
  const groups = [
    g("Sync", true, 5),
    g("Deploy", false, 2),
    g("Pull", false, 0),
  ];
  assert.deepEqual(groups.map(sectionOf), [
    "Current Failures",
    "Past Failures",
    "Other Jobs",
  ]);
  const out = renderToStaticMarkup(
    <GroupTable
      page={{
        groups,
        total: 9,
        failing: 1,
        recovered: 3,
        limit: 50,
        offset: 0,
        from: "2026-11-26T00:00:00Z",
      }}
      filters={none}
      version={0}
      run=""
      onOpen={() => {}}
      onOffset={() => {}}
    />,
  );
  assert.match(
    out,
    /Current Failures<span>1 job<[\s\S]*Sync[\s\S]*Past Failures<span>3 jobs<[\s\S]*Deploy[\s\S]*Other Jobs<span>5 jobs<[\s\S]*Pull/,
  );
  const f = parseLine("state:failed shop");
  assert.equal(
    groupsQuery(f, 50),
    "/jobs/groups?state=failed&q=shop&offset=50",
  );
  assert.equal(groupsQuery(none), "/jobs/groups");
  // A group's runs are not searched by words again: that reads the output.
  assert.equal(
    groupQuery(f, "k", "2026-11-26T00:00:00Z"),
    "/jobs?state=failed&group=k&from=2026-11-26T00%3A00%3A00Z",
  );
});

test("a workspace's own tab lists its alerts, and offers every workspace's", async () => {
  const mine = "/alerts/triage?workspace=infrastructure",
    list = () => <AlertList user={user} area="Infrastructure" />;
  const own = await at("#Alerts?workspace=infrastructure", () =>
    visit(list, { [mine]: page() }),
  );
  assert.match(
    own,
    /aria-pressed="true">Infrastructure<span[^>]*>6<\/span><\/button><button type="button" aria-pressed="false">All Workspaces<span[^>]*>148</,
  );
  assert.doesNotMatch(own, /<th>Workspace<\/th>/);
  // All Workspaces names each alert's.
  const every = await at("#Alerts", () =>
    visit(list, {
      "/alerts/triage": page({
        groups: [
          group({ alert: alert(1, { workspace: "backup-recovery" }) }),
          group({ key: "g2", count: 1, alert: alert(2) }),
        ],
      }),
    }),
  );
  assert.match(every, /aria-pressed="true">All Workspaces/);
  assert.match(
    every,
    /<th>Workspace<\/th>[\s\S]*<td>Backup &amp; Recovery<\/td>[\s\S]*None/,
  );
  // The page's own workspace has no choice to make.
  assert.doesNotMatch(
    await visit(() => <AlertList user={user} />, { "/alerts/triage": page() }),
    /All Workspaces/,
  );
  const quiet = await at("#Alerts?workspace=infrastructure", () =>
    visit(list, {
      [mine]: page({
        groups: [],
        total: 0,
        matching: 0,
        workspaces: [{ id: "observe", count: 2 }],
      }),
    }),
  );
  assert.match(
    quiet,
    /No Open Alerts in Infrastructure[\s\S]*Other workspaces have 2 open alerts\.[\s\S]*Show All Workspaces/,
  );
});
