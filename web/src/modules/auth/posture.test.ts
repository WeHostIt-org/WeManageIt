import assert from "node:assert/strict";
import { test } from "../observe/lib/testing";
import { parts, summary } from "./posture";

const read = (page: string, answer: unknown) =>
  parts.find((p) => p.page === page)!.read(answer as never);

test("a part that is off or empty is never shown as good", () => {
  for (const [page, answer] of [
    ["Vulnerabilities", { open: {}, exploited: 0, overdue: 0, artifacts: [] }],
    ["Compliance", { open: {}, score: { effective: null } }],
    [
      "Detections",
      {
        open: 0,
        hits24h: 0,
        engine: { enabled: false },
        rules: { enabled: 4 },
      },
    ],
    ["Firewall", { reading: 0, unavailable: 0, conflicts: 0 }],
    ["File Integrity", { servers: [{ enabled: false }], changes24h: 0 }],
    ["Secret Scanning", { enabled: false, available: true, open: 0 }],
  ] as const)
    assert.equal(read(page, answer).tone, "unknown", page);
});

test("each part says what is open", () => {
  assert.deepEqual(
    read("Vulnerabilities", {
      open: { critical: 1, high: 2, low: 3 },
      exploited: 0,
      overdue: 2,
      artifacts: [{}],
    }),
    {
      tone: "bad",
      text: "6 open findings: 1 critical, 2 high, 2 overdue",
    },
  );
  assert.deepEqual(read("Identity & access", { findings: ["A", "B"] }), {
    tone: "warn",
    text: "A, and 1 more",
  });
  assert.deepEqual(read("Cases", [{ overdue: "respond" }]), {
    tone: "bad",
    text: "1 open Case, 1 past a target",
  });
  assert.equal(
    read("Compliance", { open: {}, score: { effective: 91.6 } }).text,
    "Score 92%, no open findings",
  );
});

test("the summary waits for every answer and names parts not known", () => {
  assert.match(summary(["good", undefined]).text, /^Reading/);
  assert.deepEqual(summary(["good", "warn", "bad", "unknown"]), {
    tone: "bad",
    text: "2 of 4 parts need attention, 1 not known",
  });
  assert.match(summary(["good", "unknown"]).text, /1 of 2 parts are not known/);
  assert.equal(summary(["good", "neutral"]).tone, "good");
});
