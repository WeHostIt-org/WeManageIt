import { assert, test } from "../observe/lib/testing";
import {
  describeVerification,
  presetOf,
  replayGuard,
  slugFrom,
  sourceState,
  type Source,
} from "./sourcesModel";

const now = Date.parse("2026-11-15T12:00:00Z");
function source(over: Partial<Source>): Source {
  return {
    id: "s",
    slug: "s",
    name: "S",
    description: "",
    kind: "generic",
    mode: "webhook",
    enabled: true,
    verification: { method: "hmac" },
    mapping: { type: "x" },
    allowCidrs: [],
    ratePerMin: 60,
    endpoint: "",
    hasSecret: true,
    previousSecretUntil: null,
    lastEventAt: null,
    lastError: "",
    rejectedCount: 0,
    events24h: 0,
    version: 1,
    createdAt: "",
    updatedAt: "",
    deletedAt: null,
    ...over,
  };
}

test("a source's state follows Trash, pause, refusals and recent events", () => {
  const recent = "2026-11-15T11:00:00Z";
  assert.equal(sourceState(source({ lastEventAt: recent }), now), "Receiving");
  assert.equal(sourceState(source({}), now), "Idle");
  assert.equal(
    sourceState(source({ lastEventAt: "2026-11-13T11:00:00Z" }), now),
    "Idle",
  );
  assert.equal(
    sourceState(
      source({ lastEventAt: recent, lastError: "Rejected a request: x" }),
      now,
    ),
    "Rejecting",
  );
  assert.equal(
    sourceState(source({ enabled: false, lastError: "Rejected" }), now),
    "Paused",
  );
  assert.equal(
    sourceState(source({ mode: "poll", lastError: "401 Unauthorized" }), now),
    "Failing",
  );
  assert.equal(
    sourceState(source({ mode: "poll", pluginMissing: true }), now),
    "Plugin Not Installed",
  );
  assert.equal(
    sourceState(source({ deletedAt: recent, enabled: false }), now),
    "In Trash",
  );
});

test("an address is made from a name", () => {
  assert.equal(slugFrom("Status Checker (old)"), "status-checker-old");
  assert.equal(slugFrom("  GitLab · acme_ops "), "gitlab-acme-ops");
  assert.equal(slugFrom("x".repeat(70) + " y").length, 63);
});

test("verification and replay guard read as sentences", () => {
  const v = {
    method: "hmac" as const,
    header: "X-Signature",
    timestampHeader: "X-Timestamp",
    toleranceSeconds: 300,
    deliveryHeader: "X-Delivery-Id",
  };
  assert.equal(
    describeVerification(v),
    "Signature (HMAC SHA-256) in X-Signature, timestamp in X-Timestamp",
  );
  assert.equal(
    replayGuard(v),
    "Refuse timestamps more than 300 seconds off, and refuse a repeated X-Delivery-Id for 24 h",
  );
  assert.equal(
    describeVerification({ method: "token" }),
    "Token in X-Webhook-Token",
  );
  assert.equal(
    describeVerification({ method: "path" }),
    "Secret in the address",
  );
  assert.equal(replayGuard({ method: "bearer" }), "None");
});

test("a source whose built-in preset is gone is a Generic Webhook source", () => {
  const presets = [
    { key: "generic", name: "Generic Webhook" },
    { key: "gitlab", name: "GitLab" },
  ];
  assert.equal(presetOf(source({ kind: "gitlab" }), presets)?.name, "GitLab");
  assert.equal(
    presetOf(source({ kind: "wehostit-website" }), presets)?.key,
    "generic",
  );
  assert.equal(
    presetOf(source({ kind: "plugin:acme:orders", mode: "poll" }), presets),
    undefined,
  );
  assert.equal(
    presetOf(source({ kind: "plugin:acme:hooks" }), presets),
    undefined,
  );
  assert.equal(
    presetOf(source({ kind: "core", mode: "internal" }), presets),
    undefined,
  );
});
