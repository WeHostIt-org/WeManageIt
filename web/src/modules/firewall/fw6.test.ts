import { assert, test } from "../observe/lib/testing";
import {
  cfRuleStateText,
  emptySpec,
  minutesText,
  modeText,
  parseEntries,
  responseStateText,
} from "./fw6";

test("rule modes and response states are words, not only colour", () => {
  for (const m of ["dry_run", "approval", "enforce", "paused"] as const) {
    assert(modeText(m).text.length > 0, m);
  }
  assert(modeText("dry_run").text === "Dry Run", "dry run");
  for (const s of [
    "dry_run",
    "protected",
    "held",
    "active",
    "partial",
    "failed",
    "expired",
    "undone",
  ]) {
    assert(responseStateText(s).tone !== "unknown", s);
  }
  assert(
    cfRuleStateText("changed").text === "Changed in Cloudflare",
    "changed",
  );
});

test("durations read as days, hours or minutes", () => {
  assert(minutesText(240) === "4 hours", minutesText(240));
  assert(minutesText(1440) === "1 day", minutesText(1440));
  assert(minutesText(90) === "90 minutes", minutesText(90));
  assert(minutesText(1) === "1 minute", minutesText(1));
});

test("list entries keep their notes and skip comments", () => {
  const list = parseEntries(
    "# scanners\n203.0.113.0/24 scanner farm\n198.51.100.7 # brute force\n\n",
  );
  assert(list.length === 2, JSON.stringify(list));
  assert(list[0].network === "203.0.113.0/24", list[0].network);
  assert(list[0].note === "scanner farm", list[0].note);
  assert(list[1].note === "brute force", list[1].note);
});

test("a new rule starts with safe defaults", () => {
  const s = emptySpec();
  assert(s.maxPerHour === 50 && s.durationMinutes === 240, "defaults");
  assert(!s.actions.includes("challenge"), "challenges are not refusals");
});
