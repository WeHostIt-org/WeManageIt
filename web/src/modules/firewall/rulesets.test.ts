import { assert, test } from "../observe/lib/testing";
import {
  changeStateText,
  confirmReady,
  driftText,
  nextRuleId,
  parseList,
  parsePortList,
  portsText,
  secondsLeft,
  type ChangePreview,
} from "./rulesets";

test("drift and change states are words, not only colour", () => {
  for (const d of [
    "in_sync",
    "not_applied",
    "drifted",
    "missing",
    "unmanaged",
    "none",
    "changing",
    "unknown",
  ])
    assert(driftText(d).text.length > 2, d);
  assert(driftText("drifted").tone === "bad");
  assert(changeStateText("confirming").text === "Waiting for Confirmation");
  assert(changeStateText("rolled_back").text === "Rolled Back");
});

test("port lists parse ports and ranges and refuse the rest", () => {
  const ok = parsePortList("22, 8000-8010 443");
  assert(ok.error === "" && ok.ports.length === 3);
  assert(ok.ports[1].from === 8000 && ok.ports[1].to === 8010);
  assert(portsText(ok.ports) === "22, 8000-8010, 443");
  assert(parsePortList("70000").error !== "");
  assert(parsePortList("10-5").error !== "");
  assert(parsePortList("22;rm").error !== "");
  assert(parseList(" 10.0.0.0/8,  192.0.2.1 ").length === 2);
});

test("the change needs both names typed back and no blocked path", () => {
  const p = {
    confirmServer: "web-1",
    confirmRuleSet: "Web Servers",
    blocked: false,
  } as ChangePreview;
  assert(confirmReady(p, "web-1", "Web Servers"));
  assert(!confirmReady(p, "web-1", "web servers"));
  assert(!confirmReady({ ...p, blocked: true }, "web-1", "Web Servers"));
});

test("countdown and rule IDs", () => {
  const now = Date.parse("2026-12-10T12:00:00Z");
  assert(secondsLeft("2026-12-10T12:01:30Z", now) === 90);
  assert(secondsLeft("2026-12-10T11:59:00Z", now) === 0);
  assert(secondsLeft(null, now) === 0);
  assert(
    nextRuleId([
      { id: "rule-2", direction: "in", action: "accept" },
      { id: "x", direction: "in", action: "drop" },
    ]) === "rule-3",
  );
});
