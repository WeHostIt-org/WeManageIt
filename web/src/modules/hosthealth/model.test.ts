import { assert, test } from "../observe/lib/testing";
import {
  collectorState,
  counted,
  daysLeft,
  fixed,
  linkSpeed,
  needsFolders,
  settingsBody,
  usedPercent,
  type CollectSettings,
} from "./model";

test("a missing reading is Unknown, never zero", () => {
  assert.equal(fixed(null, " %"), "Unknown");
  assert.equal(fixed(undefined), "Unknown");
  assert.equal(fixed(0, " %"), "0 %");
  assert.equal(usedPercent(null, 5), null);
  assert.equal(usedPercent(200, 50), 75);
  assert.equal(linkSpeed(null), "Unknown");
  assert.equal(linkSpeed(1e10), "10 Gbit/s");
  assert.equal(linkSpeed(1e8), "100 Mbit/s");
  assert.equal(counted(1, "warning"), "1 warning");
  assert.equal(counted(2, "warning"), "2 warnings");
});

test("a collector's state reads in words", () => {
  assert.deepEqual(collectorState(false, "ok"), ["neutral", "Off"]);
  assert.equal(
    collectorState(true, "not_installed")[1],
    "Program not installed",
  );
  assert.deepEqual(collectorState(true, ""), ["unknown", "No report yet"]);
  assert.deepEqual(collectorState(true, "error"), ["bad", "Failed"]);
});

test("saving keeps the version and cleans the folders", () => {
  const s: CollectSettings = {
    environmentId: "e",
    name: "web-01",
    collectors: [{ name: "certificates", on: true, intervalSeconds: 0 }],
    cpuPercent: 5,
    certificatePaths: [],
    default: false,
    editable: true,
    version: 3,
  };
  const out = settingsBody(s, " /etc/example \n\n/etc/example\n/srv/tls");
  assert.deepEqual(out.certificatePaths, ["/etc/example", "/srv/tls"]);
  assert.equal(out.version, 3);
  assert.equal(needsFolders(s, " \n"), true);
  assert.equal(needsFolders(s, "/srv/tls"), false);
});

test("days left count down to a certificate's end", () => {
  const now = Date.parse("2026-12-01T00:00:00Z");
  assert.equal(daysLeft("2026-12-03T02:00:00Z", now), 2);
  assert.equal(daysLeft("2026-11-30T12:00:00Z", now), -1);
});
