import { assert, test } from "../observe/lib/testing";
import { tenantFromPath } from "./enter";
import { accentProblem, contrast, worstContrast } from "./contrast";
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
    assert.ok(k.startsWith("tenancy.") || k === "audit.erase", k);
    assert.ok(/^[A-Z]/.test(v), v);
    assert.ok(!v.includes("—"), v);
  }
  assert.equal(actionLabel("other.thing"), "other.thing");
});

test("accent colours keep Graphite's contrast, as Core checks", () => {
  assert.ok(Math.abs(contrast("#000000", "#ffffff") - 21) < 0.01);
  // Graphite's own accents pass their themes.
  assert.equal(accentProblem("#00788c", "light"), "");
  assert.equal(accentProblem("#00cbea", "dark"), "");
  assert.equal(accentProblem("", "light"), "");
  assert.ok(worstContrast("#0b5cad", "light") >= 4.5);
  assert.ok(accentProblem("#ffff00", "light").includes("darker"));
  assert.ok(accentProblem("#00788c", "dark").includes("lighter"));
  for (const bad of ["red", "#fff", "#00788c;x", "url(x)"])
    assert.ok(accentProblem(bad, "light").includes("#rrggbb"), bad);
});
