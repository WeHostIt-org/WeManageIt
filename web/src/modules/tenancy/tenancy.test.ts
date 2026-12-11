import { assert, test } from "../observe/lib/testing";
import { tenantFromPath } from "./enter";
import {
  actionLabel,
  actionLabels,
  roleLabel,
  statusLabels,
  statusTone,
  tenantRoles,
} from "./types";

test("tenantFromPath reads a tenant's sign-in address only", () => {
  assert.equal(tenantFromPath("/t/acme"), "acme");
  assert.equal(tenantFromPath("/t/acme-labs/"), "acme-labs");
  assert.equal(tenantFromPath("/t/a1b"), "a1b");
  for (const path of [
    "/",
    "/t/",
    "/t/ab",
    "/t/Acme",
    "/t/acme-",
    "/t/1acme",
    "/t/acme/settings",
    "/t/acme?x=1",
    "/x/acme",
    "/t/" + "a".repeat(41),
  ])
    assert.equal(tenantFromPath(path), "", path);
});

test("every tenant role and status has words", () => {
  for (const r of tenantRoles) assert.notEqual(roleLabel(r), r);
  assert.equal(roleLabel("platform"), "Platform Staff");
  assert.equal(roleLabel("unknown"), "unknown");
  for (const s of Object.keys(statusLabels))
    assert.ok(statusLabels[s as keyof typeof statusLabels]);
});

test("status tones never rely on colour alone for suspended", () => {
  assert.equal(statusTone("active"), "good");
  assert.equal(statusTone("suspended"), "warn");
  assert.equal(statusTone("archived"), "neutral");
});

test("activity names read as sentences, unknown ones pass through", () => {
  for (const [k, v] of Object.entries(actionLabels)) {
    assert.ok(k.startsWith("tenancy."), k);
    assert.ok(/^[A-Z]/.test(v), v);
    assert.ok(!v.includes("—"), v);
  }
  assert.equal(actionLabel("other.thing"), "other.thing");
});
