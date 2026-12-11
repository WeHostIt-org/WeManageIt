import { assert, test } from "../observe/lib/testing";
import {
  addressText,
  anomalyText,
  cappedText,
  firstRows,
  emptyCustom,
  engineText,
  groupLabel,
  hostText,
  idsConfirmReady,
  nextCustomSID,
  parseSIDs,
  severityText,
  type IDSChangePreview,
  type IDSHost,
} from "./idsmodel";

test("severities and engine states are words, not only colour", () => {
  assert(severityText(1).text === "High", "high");
  assert(severityText(2).text === "Medium", "medium");
  assert(severityText(3).text === "Low", "low");
  assert(severityText(9).text === "Unknown", "unknown");
  assert(
    engineText({ engine: "suricata", state: "running", mode: "inline" })
      .text === "Suricata Inline",
    "inline is named",
  );
  assert(
    engineText({ engine: "zeek", state: "absent" }).text === "No Zeek",
    "absent",
  );
  const host = { state: "ok", alerting: true } as IDSHost;
  assert(hostText(host).text === "Alerting", "alerting");
  assert(
    hostText({ ...host, alerting: false }).text === "Watching",
    "watching",
  );
  assert(hostText({ ...host, state: "" }).text === "Not Read Yet", "not read");
  assert(anomalyText("high_entropy") === "Random-Looking Name", "anomaly");
});

test("group labels read as words", () => {
  assert(groupLabel("emerging-user_agents") === "User Agents", "user agents");
  assert(groupLabel("emerging-p2p") === "P2P", "p2p");
  assert(groupLabel("emerging-adware_pup") === "Adware PUP", "adware");
});

test("signature IDs are parsed and bad ones named", () => {
  const p = parseSIDs("2010935, 2013028 2010935,x, -1");
  assert(p.sids.join() === "2010935,2013028", p.sids.join());
  assert(p.bad.join() === "x,-1", p.bad.join());
  assert(parseSIDs("").sids.length === 0, "empty");
});

test("custom signatures get a free ID from 1,000,001", () => {
  const a = emptyCustom(nextCustomSID([]));
  assert(a.sid === 1000001, String(a.sid));
  assert(nextCustomSID([a]) === 1000002, "next");
  assert(a.dest === "$HOME_NET" && a.priority === 3, "defaults");
});

test("a change is ready only when both names match and it changes something", () => {
  const p = {
    confirmServer: "web-1",
    confirmRuleSet: "Web Servers",
    unchanged: false,
  } as IDSChangePreview;
  assert(idsConfirmReady(p, " web-1 ", "Web Servers"), "ready");
  assert(!idsConfirmReady(p, "web-1", "web servers"), "case matters");
  assert(
    !idsConfirmReady({ ...p, unchanged: true }, "web-1", "Web Servers"),
    "unchanged",
  );
});

test("addresses show their port, IPv6 in brackets", () => {
  assert(addressText("198.51.100.9", 22) === "198.51.100.9:22", "v4");
  assert(addressText("2001:db8::1", 443) === "[2001:db8::1]:443", "v6");
  assert(addressText("", 0) === "-", "none");
});

test("long tables stay short on phones; capped Servers say so", () => {
  assert(firstRows(true) === 5 && firstRows(false) === 25, "first rows");
  assert(cappedText({ cappedAt: null }) === "", "not capped");
  assert(
    cappedText({ cappedAt: "2026-12-10T10:00:00Z" }).includes("not kept"),
    "capped",
  );
});
