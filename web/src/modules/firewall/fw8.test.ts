import { assert, test } from "../observe/lib/testing";
import {
  auditActionLabel,
  bytesText,
  emptyHunt,
  firewallAlert,
  sortAlerts,
  huntParams,
  huntSummary,
  looksLikeAddress,
  scheduleStateText,
  type Schedule,
} from "./fw8";

test("hunt parameters leave out empty filters", () => {
  assert(huntParams(emptyHunt()) === "hours=24", huntParams(emptyHunt()));
  const q = {
    ...emptyHunt(),
    sources: ["host_fw", "crowdsec"],
    address: " 203.0.113.0/24 ",
    port: 22,
    text: "wp-login",
    hours: 168,
  };
  const p = new URLSearchParams(huntParams(q, { format: "csv" }));
  assert(p.get("sources") === "host_fw,crowdsec", "sources");
  assert(p.get("address") === "203.0.113.0/24", "address trimmed");
  assert(p.get("port") === "22" && p.get("hours") === "168", "port, hours");
  assert(p.get("format") === "csv" && !p.has("status"), "extra, no status");
  const s = huntSummary(q, (x) => x.toUpperCase());
  assert(s.includes("HOST_FW") && s.includes("port 22"), s);
  assert(s.endsWith("last 7 days"), s);
});

test("addresses and ranges are recognised before asking Core", () => {
  for (const ok of [
    "203.0.113.7",
    "203.0.113.0/24",
    "2001:db8::1",
    "2001:db8::/32",
  ])
    assert(looksLikeAddress(ok), ok);
  for (const bad of ["", "example.com", "300.1.1.1", "1.2.3.4/40", "1.2.3"])
    assert(!looksLikeAddress(bad), bad);
});

test("schedule states are words, not only colour", () => {
  const base = { enabled: true, lastState: "" } as Schedule;
  assert(scheduleStateText(base).text === "Not Run Yet", "new");
  assert(
    scheduleStateText({ ...base, lastState: "failed" }).tone === "bad",
    "failed",
  );
  assert(
    scheduleStateText({ ...base, enabled: false }).text === "Paused",
    "paused",
  );
  assert(
    scheduleStateText({ ...base, lastState: "skipped" }).text.length > 0,
    "skipped",
  );
});

test("the Alerts tab keeps firewall, CrowdSec and Fail2ban alerts", () => {
  assert(firewallAlert("firewall_ids"), "firewall");
  assert(firewallAlert("crowdsec_down"), "crowdsec");
  assert(firewallAlert("fail2ban_jail_down"), "fail2ban");
  assert(!firewallAlert("container_down"), "other");
});

test("open alerts are sorted by level, then newest first", () => {
  const list = sortAlerts([
    { level: "info", startedAt: "2026-12-10T10:00:00Z" },
    { level: "critical", startedAt: "2026-12-09T10:00:00Z" },
    { level: "warning", startedAt: "2026-12-10T09:00:00Z" },
    { level: "critical", startedAt: "2026-12-10T08:00:00Z" },
  ]);
  assert(
    list.map((a) => a.level).join() === "critical,critical,warning,info",
    JSON.stringify(list),
  );
  assert(list[0].startedAt === "2026-12-10T08:00:00Z", "newest critical");
});

test("audit actions read as words on the person page", () => {
  assert(
    auditActionLabel("firewall.rules.apply") === "Rules Apply",
    auditActionLabel("firewall.rules.apply"),
  );
  assert(
    auditActionLabel("crowdsec.decision_add") === "CrowdSec: Decision Add",
    auditActionLabel("crowdsec.decision_add"),
  );
  assert(
    auditActionLabel("fail2ban.ban") === "Fail2ban: Ban",
    auditActionLabel("fail2ban.ban"),
  );
});

test("byte counts read as units", () => {
  assert(bytesText(512) === "512 B", bytesText(512));
  assert(bytesText(2048) === "2.0 KB", bytesText(2048));
});
