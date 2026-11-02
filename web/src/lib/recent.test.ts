import { assert, test } from "../modules/observe/lib/testing";
import { recentVisits } from "./recent";

function stored(list: unknown) {
  const items: Record<string, string> = {
    "wmi.recent.u1": JSON.stringify(list),
  };
  (globalThis as any).localStorage = {
    getItem: (k: string) => items[k] ?? null,
    setItem: (k: string, v: string) => (items[k] = v),
  };
}

test("page visits stored in sentence case show Title Case", () => {
  stored([
    {
      hash: "Incidents overview",
      title: "Incidents overview",
      kind: "Operate",
      at: 2,
    },
    { hash: "Service map", title: "Service map", kind: "Observe", at: 1 },
  ]);
  const [a, b] = recentVisits("u1");
  assert.equal(a.title, "Incidents Overview");
  assert.equal(b.title, "Service Map");
  assert.equal(a.kind, "Incidents");
  assert.equal(b.kind, "Infrastructure");
});

test("resource visits keep their stored names", () => {
  stored([
    {
      hash: "Stacks/abc/overview",
      title: "my-stack",
      kind: "Stack",
      context: "prod",
      at: 1,
    },
  ]);
  const [v] = recentVisits("u1");
  assert.equal(v.title, "my-stack");
  assert.equal(v.context, "prod");
});

test("a Settings category visit shows the category's current title", () => {
  stored([
    { hash: "settings/platform", title: "Platform", kind: "Settings", at: 2 },
    { hash: "Settings", title: "settings", kind: "Settings", at: 1 },
  ]);
  const [a, b] = recentVisits("u1");
  assert.equal(a.title, "Updates & Platform");
  assert.equal(a.kind, "Settings");
  assert.equal(b.title, "Settings");
});
