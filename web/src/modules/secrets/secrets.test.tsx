import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { HandoverTable } from "./Access";
import { DeleteView } from "./Dialogs";
import {
  counts,
  dateInput,
  fromDateInput,
  matches,
  pendingText,
  reasonProblem,
  clearCopied,
  revealStep,
  settingsChanges,
  settingsInput,
  settingsProblems,
  turnsOff,
  usesText,
  type Impact,
  type RevealState,
  type Secret,
  type Settings,
  type SettingsView,
} from "./model";
import { RevealView } from "./RevealDialog";
import { place, RequestsTable, SecretsTable, UsageTable } from "./Secrets";

const secret: Secret = {
  id: "s1",
  source: "shared",
  sourceLabel: "Shared Configuration",
  ref: "DB_PASSWORD",
  name: "DB_PASSWORD",
  workspaceId: "",
  backend: "core",
  detail: "",
  reference: false,
  managed: false,
  owner: "Platform Team",
  ownerKind: "",
  ownerRef: "",
  production: false,
  purpose: "Shop database",
  sensitivity: "high",
  expiresAt: null,
  expiresOn: null,
  createdAt: "2026-01-01T00:00:00Z",
  changedAt: null,
  lastUsedAt: null,
  firstSeen: "2026-01-01T00:00:00Z",
  seenAt: "2026-01-02T00:00:00Z",
  gone: false,
  version: 1,
  uses: 2,
  servers: 1,
  tracked: true,
  canReveal: true,
  canRotate: true,
  canDelete: true,
  findings: [{ kind: "weak", level: "warning", text: "Short value" }],
};
const key: Secret = {
  ...secret,
  id: "s2",
  source: "api_key",
  sourceLabel: "API Key",
  name: "deploy",
  owner: "",
  purpose: "",
  uses: 0,
  servers: 0,
  tracked: false,
  canReveal: false,
  canRotate: false,
  canDelete: false,
  findings: [{ kind: "unused", level: "info", text: "Nothing used it" }],
};
const nothing = () => {};

test("the list names secrets and offers a reveal only where Core allows one", () => {
  const html = renderToStaticMarkup(
    <SecretsTable
      items={[secret, key]}
      onOpen={nothing}
      onReveal={nothing}
      onEdit={nothing}
      onDelete={nothing}
    />,
  );
  assert.ok(html.includes('aria-label="Reveal DB_PASSWORD"'));
  assert.ok(!html.includes('aria-label="Reveal deploy"'));
  assert.ok(html.includes("More actions for deploy"));
  assert.ok(html.includes("2 uses on 1 Server"));
  assert.ok(html.includes("Not tracked"));
});

test("filters search metadata, source and findings", () => {
  const none = { text: "", source: "", finding: "" } as const;
  assert.ok(matches(secret, { ...none, text: "platform" }));
  assert.ok(!matches(key, { ...none, text: "platform" }));
  assert.ok(!matches(secret, { ...none, source: "api_key" }));
  assert.ok(matches(secret, { ...none, finding: "weak" }));
  assert.ok(!matches(key, { ...none, finding: "weak" }));
  assert.ok(!matches({ ...key, findings: [] }, { ...none, finding: "any" }));
  assert.deepEqual(counts([secret, key, { ...secret, gone: true }]), {
    secrets: 2,
    attention: 1,
    expiring: 0,
    unused: 1,
  });
  assert.equal(usesText({ uses: 0, servers: 0, tracked: true }), "Nothing");
});

test("a reveal holds the value only while it is shown", () => {
  const answer = {
    state: "revealed" as const,
    requestId: "r",
    value: "the-value",
    hideSeconds: 2,
  };
  let s: RevealState = { step: "ask", error: "" };
  // An answer nobody waits for is dropped, value and all.
  assert.deepEqual(revealStep(s, { type: "answer", answer }), s);
  s = revealStep(s, { type: "send" });
  s = revealStep(s, { type: "answer", answer });
  assert.deepEqual(s, { step: "shown", value: "the-value", left: 2 });
  s = revealStep(s, { type: "tick" });
  s = revealStep(s, { type: "tick" });
  assert.deepEqual(s, { step: "hidden" });
  const shown: RevealState = { step: "shown", value: "the-value", left: 9 };
  assert.deepEqual(revealStep(shown, { type: "hide" }), { step: "hidden" });
  assert.deepEqual(
    revealStep(
      { step: "sending" },
      {
        type: "answer",
        answer: { state: "waiting", requestId: "r", hideSeconds: 30 },
      },
    ),
    { step: "waiting" },
  );
  assert.deepEqual(
    revealStep({ step: "sending" }, { type: "fail", error: "No" }),
    { step: "ask", error: "No" },
  );
});

test("the reveal dialog asks for a reason, shows, and hides", () => {
  const draw = (
    state: RevealState,
    more: Partial<Parameters<typeof RevealView>[0]> = {},
  ) =>
    renderToStaticMarkup(
      <RevealView
        name="DB_PASSWORD"
        state={state}
        secondApprover={false}
        reason=""
        onReason={nothing}
        onSend={nothing}
        onHide={nothing}
        onCopy={nothing}
        onClose={nothing}
        {...more}
      />,
    );
  const ask = draw({ step: "ask", error: "" });
  assert.ok(ask.includes("Reveal Value"));
  assert.ok(/<button[^>]*disabled[^>]*>Reveal Value/.test(ask));
  assert.ok(
    !/<button[^>]*disabled[^>]*>Reveal Value/.test(
      draw({ step: "ask", error: "" }, { reason: "Checking a login" }),
    ),
  );
  assert.ok(
    draw({ step: "ask", error: "" }, { secondApprover: true }).includes(
      "Ask for Approval",
    ),
  );
  const open = draw({ step: "ask", error: "" }, { approved: true });
  assert.ok(open.includes("Open Value") && !open.includes("Reason"));
  const shown = draw({ step: "shown", value: "the-value", left: 1 });
  assert.ok(shown.includes("the-value"));
  assert.ok(shown.includes("Hidden in 1 second."));
  assert.ok(shown.includes('role="timer"'));
  for (const s of [{ step: "hidden" }, { step: "waiting" }] as RevealState[])
    assert.ok(!draw(s).includes("the-value"));
  assert.ok(reasonProblem("  a  "));
  assert.equal(reasonProblem("A good reason"), "");
});

test("deleting says what breaks and who must approve", () => {
  const impact: Impact = {
    usages: [
      {
        kind: "stack",
        ref: "1",
        name: "shop",
        serverId: "e",
        server: "edge",
        detail: "",
        redeploy: true,
      },
    ],
    redeploy: 1,
    live: 0,
    fresh: false,
    scannedAt: "2026-01-01T00:00:00Z",
  };
  const html = renderToStaticMarkup(
    <DeleteView secret={secret} impact={impact} />,
  );
  assert.ok(html.includes("shop (Stack, edge)"));
  assert.ok(html.includes("Another administrator has to approve"));
  assert.ok(html.includes("may be out of date"));
  const free = renderToStaticMarkup(
    <DeleteView
      secret={secret}
      impact={{ ...impact, usages: [], redeploy: 0, fresh: true }}
    />,
  );
  assert.ok(!free.includes("Another administrator"));
  assert.ok(
    renderToStaticMarkup(<UsageTable usages={impact.usages} />).includes(
      "Needs a redeploy",
    ),
  );
});

test("an approved reveal can be opened by whoever asked", () => {
  const request = {
    id: "r",
    kind: "reveal" as const,
    username: "ann",
    reason: "Checking a login",
    state: "approved" as const,
    approver: "bob",
    createdAt: "2026-01-01T00:00:00Z",
    openUntil: null,
    doneAt: null,
    canOpen: true,
    breakGlass: false,
  };
  const draw = (canOpen: boolean) =>
    renderToStaticMarkup(
      <RequestsTable requests={[{ ...request, canOpen }]} onOpen={nothing} />,
    );
  assert.ok(draw(true).includes("Open Value"));
  assert.ok(!draw(false).includes("Open Value"));
});

test("settings are checked and their changes named", () => {
  const s: Settings = {
    scanMinutes: 15,
    unusedDays: 90,
    staleDays: 180,
    expiringDays: 30,
    maxConsumers: 10,
    alerts: true,
    secondApprover: true,
    approveRotations: false,
    productionApprover: false,
    breakGlass: false,
    grantedReveals: false,
    notifyOwner: true,
    accessHours: 720,
    revealMinutes: 15,
    hideSeconds: 30,
    stuckDays: 14,
    healthMinutes: 5,
    tokenDays: 7,
    searchHours: 24,
    logSeenDays: 30,
    commitScan: false,
    commitMinutes: 15,
    commitLimit: 200,
    commitEntropy: true,
    commitExclude: "",
    bindNeedsGrant: true,
    hostGroupTags: "",
    backendApprover: false,
    aiFiles: false,
    leaseHours: 24,
    filesApprover: true,
    filesMinutes: 5,
    filesKeepHours: 24,
    filesDropOnStop: false,
    filesDropSensitive: true,
    version: 0,
  };
  assert.deepEqual(settingsProblems(s), []);
  assert.equal(settingsProblems({ ...s, hideSeconds: 1 }).length, 1);
  assert.equal(settingsProblems({ ...s, commitLimit: 1001 }).length, 1);
  assert.equal(
    settingsProblems({ ...s, commitExclude: "a\n".repeat(101) }).length,
    1,
  );
  assert.deepEqual(
    settingsChanges(s, { ...s, commitScan: true, commitExclude: "x/" }),
    [
      "Scan new commits for secrets",
      "Change the paths the scan of commits leaves out",
    ],
  );
  assert.deepEqual(settingsChanges(s, { ...s, secondApprover: false }), [
    "A reveal no longer needs a second administrator",
  ]);
  assert.equal(settingsProblems({ ...s, stuckDays: 0 }).length, 1);
  // Taking a second administrator away needs a reason; adding one does not.
  assert.ok(turnsOff(s, { ...s, secondApprover: false }));
  assert.ok(!turnsOff({ ...s, secondApprover: false }, s));
  assert.ok(!turnsOff(s, { ...s, hideSeconds: 60 }));
  // So does keeping it for production only, and break-glass next to it.
  const none = { ...s, secondApprover: false };
  const some = { ...none, productionApprover: true };
  assert.ok(turnsOff(s, some));
  assert.ok(turnsOff(some, none));
  assert.ok(!turnsOff(none, some));
  assert.ok(turnsOff(some, { ...some, breakGlass: true }));
  assert.ok(!turnsOff(none, { ...none, breakGlass: true }));
  for (const k of [
    "filesApprover",
    "backendApprover",
    "bindNeedsGrant",
  ] as const) {
    assert.ok(turnsOff({ ...s, [k]: true }, { ...s, [k]: false }), k);
    assert.ok(!turnsOff({ ...s, [k]: false }, { ...s, [k]: true }), k);
    assert.equal(
      settingsChanges({ ...s, [k]: true }, { ...s, [k]: false }).length,
      1,
    );
  }
  assert.deepEqual(settingsChanges(none, some), [
    "Reveals and rotations of production secrets wait for a second administrator, others do not",
  ]);
  assert.equal(
    pendingText({
      username: "ann",
      reason: "",
      createdAt: "",
      secondApprover: true,
      approveRotations: false,
      productionOnly: true,
      breakGlass: true,
      bindings: false,
      backends: false,
      files: false,
      granted: false,
      aiFiles: false,
    }),
    "reveal secrets that are not production without a second administrator, reveal secrets at once with break-glass",
  );
  const view: SettingsView = { ...s, pending: null };
  assert.deepEqual(settingsInput(view, "One person now"), {
    ...s,
    reason: "One person now",
  });
  assert.equal(dateInput(fromDateInput("2026-05-01")), "2026-05-01");
  assert.equal(fromDateInput(""), null);
  assert.deepEqual(place("#Secrets?tab=map&secret=x"), {
    tab: "map",
    secret: "x",
  });
  assert.equal(place("#Secrets?tab=nope").tab, "inventory");
});

test("approved uses say what gets which secret and can be revoked", () => {
  const html = renderToStaticMarkup(
    <HandoverTable
      list={[
        {
          id: "h1",
          secret: "LIVE_TOKEN",
          consumer: "the Action nightly",
          username: "ann",
          approver: "bob",
          agreedAt: "2026-01-02T03:04:05Z",
          usedAt: null,
        },
      ]}
      onRevoke={() => undefined}
    />,
  );
  assert.ok(html.includes("LIVE_TOKEN") && html.includes("the Action nightly"));
  assert.ok(html.includes("bob, asked by ann") && html.includes("Never"));
  assert.ok(
    html.includes('aria-label="Revoke LIVE_TOKEN for the Action nightly"'),
  );
});

test("a copied value goes from the clipboard, and nothing else does", async () => {
  const clipboard = (held: string, read = true, write = true) => {
    const c = {
      held,
      readText: async () => {
        if (!read) throw new Error("not allowed");
        return c.held;
      },
      writeText: async (s: string) => {
        if (!write) throw new Error("not focused");
        c.held = s;
      },
    };
    return c;
  };
  for (const [c, gone, left] of [
    [clipboard("s3cret"), true, ""],
    [clipboard("a recipe"), true, "a recipe"],
    [clipboard("s3cret", false), true, ""],
    [clipboard("s3cret", true, false), false, "s3cret"],
  ] as const) {
    assert.equal(await clearCopied(c, "s3cret"), gone);
    assert.equal(c.held, left);
  }
});
