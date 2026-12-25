import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import ScoreBasis, { oldestRead, plural } from "./ScoreBasis";
import {
  findingsHref,
  isCompliance,
  routeFrom,
  scoreBasis,
  tabHref,
  type CoreBasis,
} from "../modules/compliance/score";
import { detectionBasis } from "../modules/detections/basis";
import type { Overview } from "../modules/detections/model";
import {
  averageBasis,
  findingsOf,
  serverBasis,
} from "../modules/assessments/basis";
import type {
  AssessOverview,
  AssessServer,
} from "../modules/assessments/model";
import { metric, type Report } from "../modules/incidents/model";
import { IncidentMetrics } from "../modules/incidents/Incidents";
import { ChainStatus } from "../modules/settings/Audit";

const html = renderToStaticMarkup;
const has = (text: string, ...parts: string[]) => {
  for (const p of parts) assert.ok(text.includes(p), `${p} in ${text}`);
};

test("a score names its source, what it counted, its period and its findings", () => {
  const out = html(
    <ScoreBasis
      basis={{ source: "Pack A", counted: "3 checks", period: "Today" }}
      links={[{ label: "Show Findings", href: "#Compliance?tab=findings" }]}
    />,
  );
  has(out, "Source", "Pack A", "Counted", "3 checks", "Period", "Today");
  has(out, 'href="#Compliance?tab=findings"');
  assert.ok(!out.includes("Not Counted"), "nothing left out is not shown");
});

test("counts are written with their noun", () => {
  assert.equal(plural(1, "check"), "1 check");
  assert.equal(plural(0, "check"), "0 checks");
});

test("a chart over several Servers is as old as its oldest reading", () => {
  assert.equal(
    oldestRead(["2026-12-02T10:00:00Z", null, "2026-12-01T10:00:00Z"]),
    "2026-12-01T10:00:00Z",
  );
  assert.equal(oldestRead([null, undefined]), undefined);
});

const core: CoreBasis = {
  eligible: 5,
  assessed: 3,
  other: 2,
  checks: 40,
  benchmarks: ["Linux Baseline"],
  oldestScan: "2026-12-01T10:00:00Z",
  newestScan: "2026-12-02T10:00:00Z",
};

test("a compliance score says what was assessed, ran and was waived", () => {
  const score = {
    effective: 80,
    raw: 70,
    passed: 30,
    failed: 8,
    waived: 1,
    errors: 1,
    assets: 5,
  };
  const b = scoreBasis(score, core);
  assert.equal(b.source, "Linux Baseline");
  has(String(b.counted), "3 of 5 servers", "2 containers", "40 checks ran");
  has(String(b.leftOut), "1 waived finding");
  has(String(b.period), "from", "to");
  has(
    String(
      scoreBasis(score, {
        ...core,
        benchmarks: [],
        oldestScan: null,
        newestScan: null,
      }).period,
    ),
    "No scan has finished yet",
  );
});

test("a score's findings have an address that reads back", () => {
  const href = findingsHref({ state: "waived", asset: "server:e1" });
  assert.ok(isCompliance(href));
  const { tab, filter } = routeFrom(href);
  assert.equal(tab, "findings");
  assert.equal(filter.state, "waived");
  assert.equal(filter.asset, "server:e1");
  assert.equal(routeFrom("#Compliance").tab, "overview");
  assert.equal(
    routeFrom("#Compliance?tab=nowhere&state=x").filter.state,
    "open",
  );
  assert.equal(routeFrom(tabHref("drift")).tab, "drift");
});

test("detection counts name the rules running and the sources read", () => {
  const b = detectionBasis({
    rules: { enabled: 3, tuned: 1, draft: 2, disabled: 0, failing: 1 },
    falsePositives7d: 1,
    engine: {
      sources: [
        { name: "audit", available: true, records: 1 },
        { name: "logs", available: false, records: 0 },
      ],
    },
    generatedAt: "2026-12-02T10:00:00Z",
  } as unknown as Overview);
  has(String(b.counted), "4 rules running", "1 of 2 sources");
  has(String(b.leftOut), "2 draft or disabled rules", "1 failing rule");
  has(String(b.period), "last 24 hours");
});

test("an assessment score names its packs and Servers", () => {
  const server = {
    environmentId: "e1",
    eligible: true,
    enabled: true,
    packs: ["p1"],
    score: 90,
    passed: 9,
    failed: 1,
    waived: 2,
    errors: 0,
    notApplicable: 3,
    checkedAt: "2026-12-02T10:00:00Z",
  } as unknown as AssessServer;
  const packs = [{ id: "p1", name: "SSH", checks: 15 }];
  assert.equal(serverBasis(server, packs).source, "SSH");
  has(String(serverBasis(server, packs).leftOut), "2 excepted");
  const b = averageBasis({
    servers: [server, { ...server, enabled: false, score: null }],
    packs,
  } as unknown as AssessOverview);
  has(String(b.counted), "1 of 2 Servers", "10 checks");
  has(findingsOf("e1"), "asset=server%3Ae1");
});

test("an incident metric without incidents says No Data", () => {
  assert.equal(metric(0, 0), "No Data");
  assert.equal(metric(0, 2), "Under 1 s");
  assert.equal(metric(120, 2), "2 min");
  const total = {
    key: "total",
    count: 1,
    mtta: 0,
    medianTta: 0,
    p90Tta: 0,
    mttr: 600,
    medianTtr: 600,
    p90Ttr: 600,
    mttm: 0,
    ackWithin5Minutes: 0,
    acknowledged: 0,
    resolved: 1,
  };
  const out = html(
    <IncidentMetrics
      report={
        {
          from: "2026-11-02T10:00:00Z",
          to: "2026-12-02T10:00:00Z",
          total,
          groups: [],
          people: [],
          officeHours: "",
        } as Report
      }
    />,
  );
  has(out, "last 30 days", "No Data", "None acknowledged", "10 min", "2026");
});

test("chain verification says what was checked, when and the result", () => {
  const check = {
    ok: true,
    verified: 90,
    headSeq: 100,
    head: "abcdef0123456789ff",
    unsealed: 2,
    anchor: 10,
    problems: [],
    at: "2026-12-02T10:00:00Z",
  };
  const out = html(<ChainStatus check={check} />);
  has(out, "The chain is intact", "from 11 to 100", "90 unchanged");
  has(out, "no problems", "2 waiting to be sealed", "When", "2026");
  const bad = html(
    <ChainStatus
      check={{
        ...check,
        ok: false,
        problems: [{ seq: 12, id: 4, reason: "changed" }],
      }}
    />,
  );
  has(bad, "The chain is broken", "1 problem", "Sequence 12");
});
