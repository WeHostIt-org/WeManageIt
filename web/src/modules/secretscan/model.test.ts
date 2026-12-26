import { assert, test } from "../observe/lib/testing";
import {
  kindTone,
  scannerState,
  settingsChanges,
  settingsProblems,
  statusText,
  type SecretOverview,
  type SecretSettings,
} from "./model";

const overview: SecretOverview = {
  enabled: true,
  maskAtIngest: false,
  inventory: false,
  available: true,
  open: 0,
  new24h: 0,
  resolved: 0,
  falsePositives: 0,
  byKind: [],
  kinds: [],
  scan: { lines: 0, found: 0, tookMs: 0, note: "" },
  canTriage: false,
  canSettings: false,
};

test("statusText says each status in words", () => {
  assert.deepEqual(statusText("open"), { text: "Open", tone: "bad" });
  assert.equal(statusText("resolved").text, "Resolved");
  assert.equal(statusText("false_positive").text, "False Positive");
});

test("kindTone marks keys that open systems on their own", () => {
  assert.equal(kindTone("private_key"), "bad");
  assert.equal(kindTone("password"), "warn");
});

test("scannerState explains why the scanner is not running", () => {
  assert.equal(scannerState(overview).text, "On");
  assert.equal(scannerState({ ...overview, enabled: false }).text, "Off");
  assert.equal(
    scannerState({ ...overview, enabled: false, inventory: true }).text,
    "On",
  );
  assert.match(
    scannerState({ ...overview, available: false }).text,
    /no Observe logs/,
  );
  assert.equal(
    scannerState({
      ...overview,
      scan: { ...overview.scan, note: "Reading logs failed: x" },
    }).text,
    "Failing",
  );
});

test("settings are checked and their changes said before saving", () => {
  const a: SecretSettings = {
    enabled: false,
    maskAtIngest: false,
    inventory: false,
    alertsPerDay: 20,
    version: 1,
  };
  assert.deepEqual(settingsProblems(a), []);
  assert.equal(settingsProblems({ ...a, alertsPerDay: 201 }).length, 1);
  assert.deepEqual(settingsChanges(a, a), []);
  const ch = settingsChanges(a, {
    ...a,
    enabled: true,
    maskAtIngest: true,
    inventory: true,
    alertsPerDay: 5,
  });
  assert.equal(ch.length, 4);
  assert.match(ch[2], /lines already stored are not changed/);
});
