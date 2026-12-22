// The health banner and the Instance Health panel read one report: the
// banner names what the check reads now and when, not what it read when the
// alert opened.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { BannerView, InstanceHealth } from "./HealthBanner";
import {
  bannerReading,
  HEALTH_PATH,
  showReport,
  type HealthReport,
} from "./health";
import { pageCache } from "../../lib/pagecache";

const at = "2026-12-22T10:00:00Z";
const report = (patch: Partial<HealthReport> = {}): HealthReport => ({
  checkedAt: at,
  checks: [
    {
      key: "health:disk",
      title: "Data volume",
      ok: false,
      level: "critical",
      detail: "3.1% free (3.1 GiB of 100.0 GiB)",
      action: "Free space.",
      since: "2026-12-21T08:00:00Z",
    },
  ],
  alerts: [
    {
      id: 7,
      check: "health:disk",
      level: "warning",
      title: "Data volume: 9.8% free (9.8 GiB of 100.0 GiB)",
      message: "Free space.",
      startedAt: "2026-12-21T08:00:00Z",
      acknowledged: false,
      acknowledgedBy: [],
    },
  ],
  ...patch,
});

test("the banner shows the check's current reading and its time", () => {
  const b = bannerReading(report())!;
  assert.equal(b.title, "Data volume: 3.1% free (3.1 GiB of 100.0 GiB)");
  assert.equal(b.level, "critical");
  assert.equal(b.checkedAt, at);
  const html = renderToStaticMarkup(
    <BannerView reading={b} onAlerts={() => {}} onAcknowledge={() => {}} />,
  );
  assert.ok(html.includes("3.1% free") && !html.includes("9.8% free"), html);
  assert.ok(html.includes("Checked ") && html.includes("Alert opened "), html);
});

test("banner and panel read the same shared report", () => {
  showReport(report());
  const panel = renderToStaticMarkup(<InstanceHealth />);
  const b = bannerReading(
    pageCache().snapshot<HealthReport>(HEALTH_PATH).data,
  )!;
  assert.ok(panel.includes(b.title), panel);
  assert.ok(panel.includes(new Date(b.checkedAt!).toISOString()), panel);
});

test("an alert without a check in the report keeps its own words", () => {
  const r = report({ checks: [] });
  const b = bannerReading(r)!;
  assert.equal(b.title, r.alerts[0].title);
  assert.equal(b.checkedAt, undefined);
});

test("a check that passes again is not shown with its old reading", () => {
  const r = report();
  r.checks[0] = { ...r.checks[0], ok: true, detail: "OK" };
  assert.ok(!bannerReading(r)!.title.includes("9.8%"));
});

test("acknowledged alerts leave the banner", () => {
  const r = report();
  r.alerts[0].acknowledged = true;
  assert.equal(bannerReading(r), null);
  assert.equal(bannerReading(undefined), null);
});
