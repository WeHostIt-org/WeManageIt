// Resource pages name the connection to the Server now apart from the last
// known state of what runs there, each with its own time, and refuse
// actions that need the Server while it cannot be reached. Metric tiles over
// their alert threshold say so and link to the alert.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { blockedReason, hostConnection } from "../../lib/connection";
import { HostState } from "../../components/HostState";
import { MetricStrip, Status } from "../../components/workspace";
import type {
  Container,
  Environment,
  MonitoredServer,
  Settings,
  User,
} from "../../lib/api";
import ContainerActions from "../containers/ContainerActions";
import { MenuItems, blockActions } from "../../components/RowMenu";
import { RelatedView } from "../inventory/RelatedPanel";
import type { Relationships } from "../inventory/types";
import { lastKnown } from "./stackstate";
import { tileState } from "./tiles";

const checked = Date.UTC(2026, 11, 22, 10, 30),
  read = Date.UTC(2026, 11, 22, 9, 0);
const down = hostConnection("web-1", {
  failure: "timeout",
  checkedAt: checked,
  healthAt: read,
});
const iso = (t: number) => new Date(t).toISOString();

test("a connection is connected, unreachable or still being checked", () => {
  assert.equal(hostConnection("a", undefined).state, "checking");
  assert.equal(hostConnection("a", { health: {} as never }).state, "connected");
  // Last known health beside a failure does not make it connected.
  assert.equal(
    hostConnection("a", { health: {} as never, failure: "x" }).state,
    "unreachable",
  );
  assert.equal(blockedReason(hostConnection("a", undefined)), "");
  assert.ok(blockedReason(down).includes("web-1 cannot be reached"));
});

test("connection and last known state show apart, each with its time", () => {
  const html = renderToStaticMarkup(
    <HostState connection={down} readAt={read}>
      <Status tone="good">Up 3 hours</Status>
    </HostState>,
  );
  const [connection, state] = html.split("Last known state: ");
  assert.ok(connection.includes("Unreachable"), html);
  assert.ok(connection.includes(iso(checked)), html);
  assert.ok(!connection.includes("Up 3 hours"), html);
  assert.ok(state.includes("Up 3 hours") && state.includes(iso(read)), html);
});

const actions = (blocked?: string) =>
  renderToStaticMarkup(
    <ContainerActions
      target={{ id: "c1", name: "web", state: "running" }}
      environment="e1"
      environments={[] as Environment[]}
      user={{ role: "admin" } as User}
      settings={{} as Settings}
      variant="header"
      onTerminal={() => {}}
      onChanged={() => {}}
      blocked={blocked}
    />,
  );

test("container actions are disabled with the reason while disconnected", () => {
  assert.ok(!actions().includes("disabled"), "connected");
  const html = actions(blockedReason(down));
  const buttons = html.match(/<button[^>]*>/g) ?? [];
  // Restart and Logs are off. The menu still opens, so its reasons can be
  // read.
  const off = buttons.filter((b) => !b.includes("aria-haspopup"));
  assert.equal(off.length, 2, html);
  assert.ok(
    off.every((b) => b.includes("disabled") && b.includes("cannot be")),
    html,
  );
  assert.ok(/<small[^>]*>web-1 cannot be reached/.test(html), html);
});

test("actions in the menu are off with the reason too", () => {
  let ran = 0;
  const menu = [
    { label: "Inspect", onSelect: () => ran++ },
    { label: "Remove", danger: true, onSelect: () => ran++ },
  ];
  assert.equal(blockActions(menu, ""), menu);
  const html = renderToStaticMarkup(
    <MenuItems
      actions={blockActions(menu, blockedReason(down))}
      close={() => {}}
    />,
  );
  assert.equal(html.split('aria-disabled="true"').length - 1, 2, html);
  assert.equal(html.split(">web-1 cannot be reached").length - 1, 2, html);
  assert.equal(ran, 0);
});

test("relationships show the connection, and when each state was read", () => {
  const rels = {
    asset: "s1",
    truncated: false,
    nodes: [
      { id: "s1", kind: "server", name: "web-1", health: "down" },
      {
        id: "c1",
        kind: "container",
        name: "web",
        health: "ok",
        lastSeen: iso(read),
      },
    ],
    edges: [{ id: "x", from: "c1", to: "s1", type: "runs-on" }],
  } as unknown as Relationships;
  const html = renderToStaticMarkup(
    <RelatedView
      rels={rels}
      kinds={{ kinds: [], edgeTypes: [] }}
      connection={down}
    />,
  );
  assert.ok(html.includes("Unreachable") && html.includes(iso(checked)), html);
  assert.ok(html.includes("last known, read ") && html.includes(iso(read)));
});

test("a Stack's services come from the last read of its Server", () => {
  const c = (service: string, state: string, project = "shop") =>
    ({
      Id: service,
      Names: ["/" + service],
      State: state,
      Status: state,
      Labels: {
        "com.docker.compose.project": project,
        "com.docker.compose.service": service,
      },
    }) as unknown as Container;
  const known = lastKnown(
    [c("web", "running"), c("db", "exited"), c("other", "running", "blog")],
    "shop",
  );
  assert.deepEqual(
    known.services.map((s) => s.name),
    ["web", "db"],
  );
  assert.equal(known.health, "partial");
  assert.equal(lastKnown([], "shop").health, "unknown");
});

const server = (patch: Partial<MonitoredServer> = {}) =>
  ({
    thresholds: {
      cpuWarning: 80,
      cpuCritical: 95,
      memoryWarning: 0,
      memoryCritical: 0,
      diskWarning: 80,
      diskCritical: 90,
    },
    alerts: [],
    ...patch,
  }) as unknown as MonitoredServer;

test("a tile over its threshold is critical and links to the open alert", () => {
  const s = server({
    alerts: [
      { id: 4, resource: "disk", level: "critical", resolvedAt: null },
    ] as MonitoredServer["alerts"],
  });
  const disk = tileState(s, "disk", 93);
  assert.equal(disk.level, "critical");
  assert.equal(disk.note, "Critical: at or above 90%");
  assert.equal(disk.link?.href, "#Alerts");
  const html = renderToStaticMarkup(
    <MetricStrip
      label="Summary"
      items={[
        { label: "Storage", value: "93 GiB / 100 GiB", ...disk },
        { label: "CPU", value: "12%", ...tileState(s, "cpu", 12) },
      ]}
    />,
  );
  assert.equal(html.split('data-level="critical"').length - 1, 1, html);
  assert.ok(html.includes('<a href="#Alerts">Open Storage Alert</a>'), html);
});

test("tiles below their thresholds, or without any, stay plain", () => {
  const s = server();
  assert.deepEqual(tileState(s, "cpu", 79.9), {});
  assert.equal(tileState(s, "cpu", 80).level, "warning");
  // Over the threshold with no alert open yet: link to the thresholds.
  assert.equal(tileState(s, "cpu", 96).link?.href, "#Monitoring");
  assert.deepEqual(tileState(s, "memory", 99), {}, "a threshold of 0 is off");
  assert.deepEqual(tileState(s, "disk", null), {});
  assert.deepEqual(tileState(null, "disk", 99), {});
});
