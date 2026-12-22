// A plugin connection's status keeps three facts apart: saved, the last
// explicit test, and the last successful read. "Not tested" never stands
// beside live data.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  ConnectionDetails,
  connectionVerdict,
  partState,
  type ConnectionRecord,
} from "../../components/ConnectionStatus";
import { fakeAPI } from "../../lib/liststate-testing";
import { call } from "./parts";
import { connectionRecord, forgetReads, merged, partsOf } from "./reads";
import { useLiveReads } from "./reads";
import type { Installed, View } from "./types";

const t = (minute: number) => Date.UTC(2026, 11, 22, 10, minute);
const iso = (minute: number) => new Date(t(minute)).toISOString();
const view = (source: string): View => ({ type: "table", source });
const tabs = [
  { id: "mail", label: "Mailboxes", sections: [view("mailboxes")] },
  { id: "queue", label: "Queue", sections: [view("queue"), view("holds")] },
  { id: "form", label: "Send", sections: [{ type: "form" } as View] },
];
const read = { file: "main.ts", export: "x", mode: "read" as const };
const plugin = {
  id: "dev.example.service",
  configured: true,
  testedAt: null,
  testOk: null,
  testError: "",
  lastReadAt: null,
  reads: [],
  manifest: {
    handlers: {
      mailboxes: read,
      queue: read,
      holds: read,
      send: { ...read, mode: "write" },
    },
  },
} as unknown as Installed;

test("the verdict follows the newest evidence", () => {
  const v = (r: Partial<ConnectionRecord>) =>
    connectionVerdict({ configured: true, ...r });
  assert.equal(v({ configured: false }).text, "Not connected");
  assert.equal(v({}).text, "Not tested");
  assert.ok(v({}).usable);
  assert.equal(v({ readAt: t(1) }).text, "Connected", "reads work, no test");
  assert.equal(v({ testedAt: t(1), testOk: true }).text, "Connected");
  assert.equal(v({ testedAt: t(1), testOk: false }).text, "Connection failed");
  assert.ok(!v({ testedAt: t(1), testOk: false }).usable);
  assert.equal(
    v({ testedAt: t(1), testOk: false, readAt: t(2) }).text,
    "Connected",
    "a read after a failed test",
  );
  assert.equal(
    v({ testedAt: t(1), testOk: true, readAt: t(2), readFailedAt: t(3) }).text,
    "Last read failed",
    "an old passing test hides nothing",
  );
});

test("the three facts show apart, and not tested is not said of live data", () => {
  const html = renderToStaticMarkup(
    <ConnectionDetails record={{ configured: true, readAt: t(5) }} />,
  );
  assert.ok(html.includes("Connection saved"), html);
  assert.ok(html.includes("No test with these settings"), html);
  assert.ok(html.includes("Last successful read "), html);
  assert.ok(html.includes(iso(5)), html);
  assert.ok(!html.includes("Not tested"), html);
  const tested = renderToStaticMarkup(
    <ConnectionDetails
      record={{ configured: true, testedAt: iso(1), testOk: true }}
    />,
  );
  assert.ok(tested.includes("Last test passed") && tested.includes(iso(1)));
  assert.ok(tested.includes("No successful read yet"), tested);
});

test("each tab has the health of what it reads", () => {
  const reads = merged(
    plugin,
    [
      { handler: "mailboxes", okAt: iso(3), failedAt: null, error: "" },
      { handler: "queue", okAt: iso(4), failedAt: null, error: "" },
      { handler: "holds", okAt: iso(1), failedAt: iso(4), error: "denied" },
    ],
    // The page read since, and a write that says nothing about reading.
    { mailboxes: { okAt: t(9) }, send: { failedAt: t(9), error: "no" } },
  );
  const parts = partsOf(plugin, tabs, reads);
  assert.deepEqual(
    parts.map((p) => [p.label, partState(p).text, partState(p).at]),
    [
      ["Mailboxes", "Works", t(9)],
      ["Queue", "Failed: denied", t(4)],
    ],
  );
  assert.equal(connectionRecord(plugin, reads).readAt, t(9));
  assert.equal(partState({ id: "x", label: "X" }).text, "Not read yet");
});

test("what the page reads counts at once, until the settings change", async () => {
  const path = "/plugins/dev.example.service/call/";
  const fake = fakeAPI({
    [path + "mailboxes"]: { result: [] },
    [path + "queue"]: { error: "the service said no" },
  });
  let seen: ReturnType<typeof useLiveReads> = {};
  const Probe = () => {
    seen = useLiveReads(plugin.id, "");
    return null;
  };
  const status = () => {
    renderToStaticMarkup(<Probe />);
    return connectionRecord(plugin, merged(plugin, plugin.reads, seen));
  };
  try {
    await call(plugin.id, "mailboxes");
    assert.ok(status().readAt);
    assert.equal(connectionVerdict(status()).text, "Connected");
    await call(plugin.id, "queue").then(
      () => assert.ok(false, "a handler's error is thrown"),
      () => {},
    );
    assert.equal(status().readError, "the service said no");
    forgetReads(plugin.id, "");
    assert.equal(status().readAt, undefined);
  } finally {
    fake.restore();
  }
});
