import { assert, test } from "../observe/lib/testing";
import {
  botRows,
  byDay,
  capabilityText,
  groupName,
  mergeTimeline,
  sameQuery,
  timelineLink,
  timelineText,
  worstReasons,
  type TimelineEntry,
} from "./insight";
import { labelsText, parseLabels } from "./logmapping";
import { changeStateText, comparedColumns } from "./rulesets";

const entry = (e: Partial<TimelineEntry>): TimelineEntry => ({
  at: "2026-12-28T10:00:00Z",
  kind: "event",
  title: "",
  count: 1,
  ...e,
});

test("posture: the reasons that cost most come first, over all Servers", () => {
  const r = (points: number) => ({ kind: "k" + points, text: "t", points });
  const list = worstReasons(
    {
      score: 70,
      unscored: 0,
      servers: [
        {
          environmentId: "a",
          server: "web",
          score: 60,
          reasons: [r(10), r(30)],
        },
        { environmentId: "b", server: "db", score: 80, reasons: [r(20)] },
      ],
    },
    2,
  );
  assert.deepEqual(
    list.map((x) => [x.server, x.points]),
    [
      ["web", 30],
      ["db", 20],
    ],
  );
});

test("timeline: entries say what happened, for an address and for a Server", () => {
  const e = entry({
    source: "host_fw",
    action: "block",
    count: 1200,
    detail: "22, 80",
    server: "web-01",
    title: "drop ssh",
  });
  const a = timelineText(e, "address");
  assert(a.title.startsWith("1,200 events from "), a.title);
  assert(a.title.endsWith("port 22, 80"), a.title);
  assert.equal(a.detail, "drop ssh, web-01");
  const s = timelineText({ ...e, detail: "1" }, "server");
  assert(s.title.endsWith("1 address"), s.title);
  assert.equal(s.detail, "drop ssh");
  assert.equal(
    timelineLink(entry({ kind: "case", ref: "41" })),
    "#Cases?case=41",
  );
  assert.equal(timelineLink(e), "");
});

test("timeline: an older page adds only what is new, under its day", () => {
  const a = entry({ title: "a" }),
    b = entry({ title: "b", at: "2026-12-27T10:00:00Z" });
  const list = mergeTimeline([a], [a, b]);
  assert.equal(list.length, 2);
  const days = byDay(list, (at) => new Date(at).toISOString().slice(0, 10));
  assert.deepEqual(
    days.map((d) => d.day),
    ["2026-12-28", "2026-12-27"],
  );
});

test("networks and countries are named", () => {
  assert.equal(groupName("AS64500"), "AS64500");
  assert.equal(groupName("country:NL"), "Netherlands");
});

test("Cloudflare: bot scores have their share", () => {
  const rows = botRows({
    message: "",
    automated: 25,
    likelyAutomated: 0,
    likelyHuman: 75,
    verified: 0,
    notScored: 0,
    sources: [],
  });
  assert.equal(rows[0].share, 25);
  assert.equal(rows[2].share, 75);
});

test("traffic views: the view on screen is recognised", () => {
  assert(sameQuery({ hours: 1 }, { hours: 1, server: "", port: 0 }));
  assert(!sameQuery({ hours: 1 }, { hours: 24 }));
  assert(!sameQuery({ hours: 1, port: 22 }, { hours: 1 }));
});

test("engines: capabilities in words", () => {
  assert.equal(
    capabilityText(["detect", "read_state", "apply", "rollback"]),
    "Read rules, change rules and put them back",
  );
  assert.equal(capabilityText(["ban", "unban"]), "Ban and unban");
  assert.equal(capabilityText(["detect"]), "Detect only");
  assert.equal(capabilityText([]), "Nothing yet");
});

test("log inputs: labels round trip, and half a label is refused", () => {
  assert.deepEqual(parseLabels(" host=fw-1, app = panos,"), {
    host: "fw-1",
    app: "panos",
  });
  assert.equal(
    labelsText({ host: "fw-1", app: "panos" }),
    "app=panos, host=fw-1",
  );
  for (const bad of ["host", "=x", "host="]) {
    let refused = false;
    try {
      parseLabels(bad);
    } catch {
      refused = true;
    }
    assert(refused, bad);
  }
});

test("rule sets: comparison columns and a device's change", () => {
  assert(comparedColumns(6));
  assert(!comparedColumns(7));
  assert.equal(
    changeStateText("restoring").text,
    "Putting the Previous Rules Back",
  );
});
