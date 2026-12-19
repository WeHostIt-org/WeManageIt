import { assert, test } from "../observe/lib/testing";
import {
  applySuggestion,
  cleanStep,
  changeText,
  isDestructive,
  moveStage,
  moveStep,
  newID,
  planStatus,
  plansLink,
  refName,
  removeStep,
  stepProblems,
  variablesIn,
  verifyRestores,
  waitCandidates,
  type Definition,
  type Step,
} from "./planModel";

function plan(): Definition {
  return {
    variables: [{ name: "domain", value: "shop.example.test" }],
    environments: [],
    stages: [
      {
        id: "stage-1",
        name: "Data",
        steps: [
          {
            id: "db",
            type: "manual",
            title: "Database",
            instructions: "Restore it",
          },
        ],
      },
      {
        id: "stage-2",
        name: "Apps",
        steps: [
          {
            id: "app",
            type: "manual",
            title: "App",
            instructions: "Start it",
            dependsOn: ["db"],
          },
          {
            id: "web",
            type: "manual",
            title: "Web",
            instructions: "Open {{vars.domain}}",
          },
        ],
      },
    ],
  };
}

test("moving a step by buttons does what a drag does", () => {
  const d = moveStep(plan(), { stage: 1, index: 1 }, { stage: 1, index: 0 });
  assert.deepEqual(
    d.stages[1].steps.map((s) => s.id),
    ["web", "app"],
  );
  // Into an earlier stage: a wait for a later step is dropped.
  const e = moveStep(plan(), { stage: 0, index: 0 }, { stage: 1, index: 2 });
  assert.deepEqual(e.stages[0].steps, []);
  assert.equal(e.stages[1].steps[0].dependsOn?.[0], "db");
  const f = moveStep(plan(), { stage: 1, index: 0 }, { stage: 0, index: 0 });
  assert.equal(f.stages[0].steps[0].id, "app");
  assert.equal(f.stages[0].steps[0].dependsOn?.[0], "db");
  const g = moveStage(plan(), 1, -1);
  assert.equal(g.stages[0].id, "stage-2");
  assert.equal(g.stages[0].steps[0].dependsOn, undefined);
  // The original is untouched.
  assert.equal(plan().stages[0].steps.length, 1);
});

test("removing a step removes the waits for it", () => {
  const d = removeStep(plan(), "db");
  assert.equal(d.stages[1].steps[0].dependsOn, undefined);
});

test("waits and suggestions keep the order", () => {
  assert.deepEqual(
    waitCandidates(plan(), "app").map((s) => s.id),
    ["db", "web"],
  );
  assert.deepEqual(
    waitCandidates(plan(), "db").map((s) => s.id),
    [],
  );
  const d = applySuggestion(plan(), { step: "web", after: "app", reason: "" });
  assert.deepEqual(d.stages[1].steps[1].dependsOn, ["app"]);
  const same = plan();
  assert.equal(
    applySuggestion(same, { step: "db", after: "web", reason: "" }),
    same,
  );
});

test("steps keep only their type's fields", () => {
  const s = cleanStep({
    id: "x",
    type: "wait",
    title: " Wait ",
    credential: "c",
    item: "i",
    minutes: 10,
  });
  assert.deepEqual(s, { id: "x", type: "wait", title: "Wait", minutes: 10 });
  assert.equal(
    stepProblems({ id: "x", type: "restore", title: "R" }).length,
    1,
  );
  assert.equal(stepProblems({ id: "x", type: "manual", title: "" }).length, 2);
  assert.deepEqual(variablesIn(plan().stages[1].steps[1]), ["domain"]);
});

test("labels", () => {
  assert.equal(newID(plan(), "step"), "step-1");
  assert.equal(newID(plan(), "stage"), "stage-3");
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: null,
      publishedVersion: 0,
      changed: true,
    }),
    ["Draft", "neutral"],
  );
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: {},
      publishedVersion: 1,
      changed: true,
    }),
    ["Waiting for Approval", "warn"],
  );
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: null,
      publishedVersion: 2,
      changed: false,
    }),
    ["Version 2", "good"],
  );
  assert.equal(
    changeText({
      kind: "changed",
      of: "step",
      id: "a",
      name: "App",
      fields: ["title", "target"],
    }),
    "Step App changed: title, target",
  );
  assert.equal(
    refName(
      { "credential:c": { name: "", missing: true, usable: false } },
      [],
      "credential",
      "c",
    ),
    "Missing",
  );
  assert.equal(
    refName({}, [{ id: "c", name: "Login" }], "credential", "c"),
    "Login",
  );
  assert.equal(plansLink("a b"), "#Recovery%20plans?plan=a%20b");
});

test("cutover steps keep only what they switch and are always destructive", () => {
  const s: Step = {
    id: "dns",
    type: "cutover",
    title: "Point app at the recovery site",
    provider: "dns-example|main",
    instructions: "dropped",
    records: [
      {
        zone: "z1",
        zoneName: "example.com",
        id: "r1",
        type: "A",
        name: "app.example.com",
        to: " {{vars.ip}} ",
        ttl: 60,
      },
    ],
  };
  const c = cleanStep(s);
  assert.equal(c.instructions, undefined);
  assert.equal(c.records?.[0].to, "{{vars.ip}}");
  assert.equal(c.records?.[0].ttl, 60);
  assert.ok(isDestructive(c));
  assert.deepEqual(variablesIn(c), ["ip"]);
  assert.deepEqual(stepProblems(c), []);
  assert.ok(
    stepProblems({ ...c, records: [{ ...c.records![0], to: "", ttl: 5 }] })
      .length === 2,
  );
  const m = cleanStep({ ...s, type: "maintenance" });
  assert.equal(m.maintenance, "on");
  assert.equal(m.records?.[0].to, undefined);
  assert.equal(m.records?.[0].ttl, undefined);
  assert.ok(stepProblems({ ...m, provider: "" }).length === 1);
});

test("verify steps keep only what their probe needs", () => {
  const pve: Step = {
    id: "v",
    type: "verify",
    title: "Verify",
    probe: "proxmox-backup",
    cluster: "c1",
    vmid: 120,
    target: "s1",
    backup: "p1",
    path: "/x",
  };
  const clean = cleanStep(pve);
  assert(
    clean.cluster === "c1" &&
      clean.vmid === 120 &&
      !clean.target &&
      !clean.backup &&
      !clean.path,
    "a Proxmox probe keeps the cluster and guest only",
  );
  assert(stepProblems(clean).length === 0, "a Proxmox probe is complete");
  assert(!verifyRestores(clean), "a Proxmox probe restores no policy backup");
  const db: Step = {
    id: "d",
    type: "verify",
    title: "Probe",
    probe: "sqlite",
    target: "s1",
    backup: "p1",
    path: " /srv/app/app.db ",
    cluster: "c1",
  };
  const cdb = cleanStep(db);
  assert(
    cdb.path === "/srv/app/app.db" && !cdb.cluster && verifyRestores(cdb),
    "a database probe keeps its path",
  );
  assert(
    stepProblems({ ...cdb, path: "/srv/../etc" }).length === 1,
    "a climbing path is refused",
  );
  assert(
    stepProblems({ ...cdb, probe: "" }).length === 1,
    "a verify step needs a probe",
  );
  assert(
    stepProblems({ ...pve, vmid: 5 }).length === 1,
    "a guest ID is 100 or more",
  );
});
