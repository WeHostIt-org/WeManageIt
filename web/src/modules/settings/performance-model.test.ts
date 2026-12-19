import { assert, test } from "../observe/lib/testing";
import {
  allKinds,
  answerKinds,
  formatBytes,
  limitFields,
  maxLifetime,
  memoryShare,
  sameSettings,
  type PerformanceSettings,
} from "./performance-model";

const settings = (
  over: Partial<PerformanceSettings> = {},
): PerformanceSettings => ({
  enabled: true,
  lifetimes: { proxmox: 15, registry: 120, versions: 300, cloud: 30, dns: 600 },
  seenBatchSeconds: 10,
  sampleBatchSeconds: 10,
  liveState: true,
  cacheMemoryPercent: 50,
  apiKeyPerMinute: 1200,
  webhookPerMinute: 120,
  domainPerMinute: 300,
  duplicateSeconds: 60,
  version: 1,
  ...over,
});

test("settings that differ only in version are the same", () => {
  assert.ok(sameSettings(settings(), settings({ version: 7 })));
});

test("a changed lifetime or switch is a change to save", () => {
  assert.ok(
    !sameSettings(
      settings(),
      settings({ lifetimes: { ...settings().lifetimes, dns: 0 } }),
    ),
  );
  assert.ok(!sameSettings(settings(), settings({ duplicateSeconds: 0 })));
  assert.ok(!sameSettings(settings(), settings({ liveState: false })));
  assert.ok(!sameSettings(settings(), settings({ cacheMemoryPercent: 60 })));
});

test("a missing lifetime counts as 0", () => {
  const a = settings({ lifetimes: { proxmox: 15 } });
  const b = settings({
    lifetimes: { proxmox: 15, registry: 0, versions: 0, cloud: 0, dns: 0 },
  });
  assert.ok(sameSettings(a, b));
});

test("every kind has a Title Case label", () => {
  assert.equal(answerKinds.length, 5);
  for (const k of answerKinds)
    assert.match(k.label, /^([A-Z][a-zA-Z]*)( [A-Z][a-zA-Z]*)*$/);
});

test("memory reads in plain units and shares", () => {
  assert.equal(formatBytes(512), "512 B");
  assert.equal(formatBytes(2048), "2 KB");
  assert.equal(formatBytes(268435456), "256.0 MB");
  assert.equal(memoryShare({ used: 128, limit: 256 }), "50%");
  assert.equal(memoryShare({ used: 128, limit: 0 }), "no limit set");
});

test("Proxmox answers are kept at most two minutes", () => {
  assert.equal(maxLifetime("proxmox"), 120);
  assert.equal(maxLifetime("registry"), 3600);
  assert.equal(maxLifetime("permissions"), 30);
});

test("every kind has one place on the card", () => {
  const kinds = allKinds.map((k) => k.kind);
  assert.equal(new Set(kinds).size, kinds.length);
  assert.ok(kinds.includes("permissions") && kinds.includes("catalog"));
  assert.equal(answerKinds.length + 4, kinds.length);
});

test("shared limits name each setting once, in Title Case, within Core's bounds", () => {
  const keys = limitFields.map((f) => f.key);
  assert.equal(new Set(keys).size, 4);
  for (const f of limitFields) {
    assert.match(
      f.label,
      /^([A-Z(][a-zA-Z)]*)( [A-Z(][a-zA-Z)]*|( per| on))*$/,
    );
    assert.equal(f.min, 0);
  }
  assert.equal(limitFields.find((f) => f.key === "duplicateSeconds")?.max, 600);
});
