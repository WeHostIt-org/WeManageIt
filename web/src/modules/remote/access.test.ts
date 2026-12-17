import { assert, test } from "../observe/lib/testing";
import {
  controlsText,
  emptyPolicy,
  hoursText,
  policyProblems,
  requestStatus,
  type AccessRequest,
} from "./access-api";

test("hours read as days and times", () => {
  const p = { ...emptyPolicy(), timeZone: "UTC" };
  assert(hoursText(p) === "Any time", hoursText(p));
  p.days = [1, 2, 3, 4, 5];
  assert(
    hoursText(p) === "Monday to Friday, 09:00 to 17:00 (UTC)",
    hoursText(p),
  );
  p.days = [6, 0];
  p.start = p.end = "00:00";
  assert(hoursText(p) === "Sun, Sat, all day (UTC)", hoursText(p));
});

test("controls list only what is on", () => {
  const p = emptyPolicy();
  assert(controlsText(p).length === 0, "an empty policy has no controls");
  p.approvalRequired = true;
  p.maxMinutes = 30;
  p.clipboard = true;
  p.clipboardKb = 64;
  assert(
    controlsText(p).join("|") ===
      "Approval Required|Up to 30 min|Clipboard 64 KB",
    controlsText(p).join("|"),
  );
});

test("policy problems are caught before saving", () => {
  const p = emptyPolicy();
  assert(policyProblems(p).length === 2, "name and principals are needed");
  p.name = "Payments";
  p.principals = ["group:ops"];
  assert(policyProblems(p).length === 0, policyProblems(p).join(" "));
  p.days = [1];
  p.start = "25:00";
  p.fileTransfer = true;
  p.idleMinutes = 2000;
  assert(policyProblems(p).length === 3, policyProblems(p).join(" "));
});

test("break-glass needs a chosen scope", () => {
  const p = { ...emptyPolicy(), name: "Emergency", principals: ["group:ops"] };
  p.breakGlass = true;
  assert(policyProblems(p).length === 1, "break-glass for every connection");
  p.folders = ["servers"];
  assert(policyProblems(p).length === 0, policyProblems(p).join(" "));
});

test("request status tells active, ended and waiting apart", () => {
  const now = Date.parse("2026-12-01T10:00:00Z");
  const base = {
    id: "r1",
    connectionId: "c1",
    state: "approved",
    active: true,
  } as unknown as AccessRequest;
  assert(requestStatus(base, now).label === "Active", "active");
  assert(
    requestStatus({ ...base, active: false, revokedBy: "admin" }, now).label ===
      "Ended Early",
    "revoked",
  );
  assert(
    requestStatus(
      { ...base, active: false, expiresAt: "2026-12-01T09:00:00Z" },
      now,
    ).label === "Ended",
    "expired grant",
  );
  const waiting = requestStatus(
    { ...base, state: "pending", active: false },
    now,
  );
  assert(waiting.label === "Waiting" && waiting.tone === "warn", waiting.label);
});
