import { assert, test } from "../observe/lib/testing";
import {
  nextStep,
  serviceState,
  uptimeText,
  type StatusDomain,
} from "./status";

test("a tenant's uptime never rounds a failure up to 100 %", () => {
  assert.equal(uptimeText(null), "No checks yet");
  assert.equal(uptimeText(1), "100.00%");
  assert.equal(uptimeText(0.999999), "99.99%");
});

test("a tenant's service says what is wrong in words", () => {
  assert.equal(serviceState({ status: "up", problem: "" }).text, "Working");
  assert.equal(
    serviceState({ status: "down", problem: "timed out" }).text,
    "Down: timed out",
  );
  assert.equal(serviceState({ status: "new", problem: "" }).tone, "neutral");
});

test("a tenant's status domain says the next step", () => {
  const d = {
    state: "pending",
    checkedAt: null,
    proved: false,
    reached: false,
  } as unknown as StatusDomain;
  assert.ok(nextStep(d).startsWith("Create the two records"));
  assert.ok(
    nextStep({ ...d, checkedAt: "x", reached: true }).includes("TXT record"),
  );
  assert.ok(
    nextStep({ ...d, checkedAt: "x", proved: true }).includes("CNAME record"),
  );
  assert.equal(nextStep({ ...d, state: "verified" }), "");
});
