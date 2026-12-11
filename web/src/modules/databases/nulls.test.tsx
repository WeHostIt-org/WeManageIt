// The database page for every engine, read from responses whose lists
// came as null (an older Core sent setup.commands: null for Core's own
// Valkey, which crashed the page) and from ones whose optional sections
// are missing: it shows its empty states and never throws.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { ConnectionPanels } from "./Connection";
import {
  PostgresActivity,
  PostgresOverview,
  PostgresStatements,
} from "./PostgresLive";
import {
  ValkeyClients,
  ValkeyCommands,
  ValkeyOverview,
  ValkeySlowLog,
} from "./ValkeyLive";
import {
  readInstance,
  readLiveOpen,
  readSample,
  type Engine,
  type Instance,
  type LiveOpen,
  type Sample,
} from "./model";

const engines: Engine[] = ["postgres", "valkey", "redis"];
const none = () => {};

const instance = (engine: Engine, over: Partial<Instance> = {}): Instance => ({
  id: "00000000-0000-4000-8000-0000000000d2",
  name: "Core " + engine,
  engine,
  source: "core",
  status: "core",
  environmentId: "",
  environmentName: "",
  container: "",
  image: "",
  stackId: "",
  stackName: "",
  host: "valkey",
  port: 6379,
  throughAgent: false,
  allowPrivate: false,
  tlsMode: "require",
  database: "",
  username: "",
  hasLogin: false,
  backgroundSeconds: null,
  backgroundSecondsUsed: 15,
  version: "",
  role: "",
  lastSampleAt: null,
  lastError: "",
  revision: 1,
  ...over,
});

// A sample as JSON.parse gives it when Core sent null for every list.
const nullSample = (engine: Engine) =>
  JSON.parse(
    JSON.stringify({
      at: new Date().toISOString(),
      ok: true,
      durationMs: 3,
      interval: 5,
      engine,
      gauges: null,
      rates: null,
      info: null,
      missing: null,
      postgres:
        engine === "postgres"
          ? {
              sessions: null,
              sessionsTotal: 0,
              readsAllSessions: true,
              standbys: null,
              io: null,
              statements: {
                installed: true,
                at: new Date().toISOString(),
                items: null,
                setup: null,
              },
            }
          : undefined,
      valkey:
        engine === "postgres"
          ? undefined
          : {
              commands: null,
              clients: null,
              clientsTotal: 0,
              slowLog: { entries: null, length: 0 },
              latency: null,
              pubsub: { channels: 0, patterns: 0, top: null },
              replicas: null,
            },
    }),
  ) as Sample;

// A sample from a Core that left the live sections' parts out.
const sparseSample = (engine: Engine) =>
  JSON.parse(
    JSON.stringify({
      at: new Date().toISOString(),
      ok: true,
      interval: 5,
      engine,
      postgres: engine === "postgres" ? {} : undefined,
      valkey: engine === "postgres" ? undefined : {},
    }),
  ) as Sample;

function views(engine: Engine, s: Sample) {
  if (engine === "postgres")
    return [
      <PostgresOverview key="o" sample={s} samples={[s]} />,
      <PostgresActivity
        key="a"
        sample={s}
        sensitive
        masked={false}
        onMask={none}
        longQuerySeconds={60}
        idleTransactionSeconds={60}
      />,
      <PostgresStatements key="s" sample={s} />,
    ].map((v) => renderToStaticMarkup(v));
  return [
    <ValkeyOverview key="o" sample={s} samples={[s]} />,
    <ValkeyCommands key="c" sample={s} />,
    <ValkeyClients key="l" sample={s} sensitive masked={false} onMask={none} />,
    <ValkeySlowLog key="s" sample={s} sensitive />,
  ].map((v) => renderToStaticMarkup(v));
}

test("the Connection tab takes setup commands sent as null", () => {
  for (const engine of engines)
    for (const source of ["core", "manual"] as const) {
      const raw = instance(engine, {
        source,
        status: source === "core" ? "core" : "found",
        setup: { commands: null as unknown as string[], note: "Read note" },
      });
      const i = readInstance(raw);
      assert.deepEqual(i.setup?.commands, []);
      const html = renderToStaticMarkup(
        <ConnectionPanels instance={i} detail={i} admin />,
      );
      assert.ok(html.includes("Connection"), engine);
      // Core's own with nothing to run shows no Read Access panel; one
      // without a login still shows its setup.
      assert.equal(html.includes("Read Access"), false, engine);
      assert.equal(
        html.includes("Monitoring Login Setup"),
        source === "manual",
        engine,
      );
    }
});

test("every tab shows its empty states when lists came as null", () => {
  for (const engine of engines) {
    const html = views(engine, readSample(nullSample(engine))).join("");
    const expected =
      engine === "postgres"
        ? [
            "No standbys are connected.",
            "Needs PostgreSQL 16 or later.",
            "No Sessions",
            "No Statements Yet",
          ]
        : [
            "No replicas are connected.",
            "No latency events.",
            "No Commands Yet",
            "No Clients",
            "No Slow Commands",
          ];
    for (const text of expected) assert.ok(html.includes(text), text);
  }
});

test("every tab takes a sample whose sections' parts are missing", () => {
  for (const engine of engines) {
    const html = views(engine, readSample(sparseSample(engine))).join("");
    assert.ok(
      html.includes(engine === "postgres" ? "No Sessions" : "No Commands Yet"),
      engine,
    );
  }
});

test("a sample without its live section waits for a live reading", () => {
  for (const engine of engines) {
    const s = readSample(
      JSON.parse(
        JSON.stringify({ at: new Date().toISOString(), ok: true, engine }),
      ) as Sample,
    );
    assert.deepEqual(s.missing, []);
    const html = views(engine, s).join("");
    assert.ok(
      html.includes("Waiting for a live reading"),
      engine + " waits for a live reading",
    );
  }
});

test("a live stream that opens with history null starts empty", () => {
  const open = readLiveOpen(
    JSON.parse(
      '{"interval":5,"background":15,"sensitive":true,"masked":false,"longQuerySeconds":60,"idleTransactionSeconds":60,"history":null}',
    ) as LiveOpen,
  );
  assert.deepEqual(open.history, []);
});
