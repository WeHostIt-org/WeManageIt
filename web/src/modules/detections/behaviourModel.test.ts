import { assert, test } from "../observe/lib/testing";
import {
  behaviourTone,
  bytesText,
  noiseLabel,
  replayRange,
  settingsProblems,
  stateLabel,
  warmupText,
  type BehaviourSettings,
  type BehaviourView,
} from "./behaviourModel";

const settings = (): BehaviourSettings => ({
  enabled: true,
  windowHours: 24,
  baselineDays: 14,
  alertSeverity: "medium",
  detectors: {},
  excludeNetworks: [],
  excludeDomains: [],
  excludeServers: [],
  excludeUsers: [],
  falsePositiveDays: 60,
  version: 0,
});

test("behaviour settings are checked with the server's bounds", () => {
  assert(settingsProblems(settings()).length === 0, "defaults pass");
  assert(
    settingsProblems({ ...settings(), windowHours: 0 }).length === 1,
    "window",
  );
  assert(
    settingsProblems({ ...settings(), baselineDays: 91 }).length === 1,
    "baseline",
  );
  assert(
    settingsProblems({ ...settings(), falsePositiveDays: 0 }).length === 1,
    "false-positive days",
  );
  assert(
    settingsProblems({
      ...settings(),
      excludeNetworks: ["10.0.0.0/8", "2001:db8::/32", "not a range"],
    }).length === 1,
    "networks",
  );
  assert(
    settingsProblems({
      ...settings(),
      excludeUsers: Array.from({ length: 1001 }, (_, i) => `u${i}`),
    }).length === 1,
    "total",
  );
});

test("detector states, noise and severity read plainly", () => {
  assert(stateLabel("warming") === "Learning", "warming");
  assert(stateLabel("no_data") === "No Data", "no data");
  assert(stateLabel("unknown") === "Not Run Yet", "unknown");
  assert(noiseLabel("high") === "Noisy", "noisy");
  assert(behaviourTone("high") === "bad", "high");
  assert(behaviourTone("low") === "neutral", "low");
  assert(bytesText(512) === "512 B", "bytes");
  assert(bytesText(1536) === "1.5 KB", "kilobytes");
});

test("warm-up says what is still being learned", () => {
  const view = {
    settings: settings(),
    warmupDays: 7,
    lastRun: { at: "", durationSeconds: 0, baselineDays: 2, truncated: false },
  } as unknown as BehaviourView;
  assert(warmupText(view).startsWith("Learning"), "learning");
  view.lastRun = { ...view.lastRun!, baselineDays: 9 };
  assert(warmupText(view) === "Baselines have 9 of 14 days.", "ready");
});

test("a replay window ends at the minute", () => {
  const r = replayRange(6, new Date("2026-12-18T10:30:45Z"));
  assert(r.to === "2026-12-18T10:30:00.000Z", r.to);
  assert(r.from === "2026-12-18T04:30:00.000Z", r.from);
});
