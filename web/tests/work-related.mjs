// Related on a Work issue in a real browser, no Core needed (see
// harness.mjs): linking an Action and running it from the issue.
//
//   node tests/work-related.mjs
import assert from "node:assert/strict";
import { src, start } from "./harness.mjs";

const issue = {
  key: "OPS-1",
  summary: "The shop is slow",
  can: ["edit", "link"],
};
const t = await start({
  name: "work-related",
  imports: `import { Related, useLinks } from ${src("modules/work/Related")};
function One() {
  const links = useLinks("OPS-1");
  return <Related issue={${JSON.stringify(issue)}} writable links={links} />;
}`,
  pages: `{ related: () => <One /> }`,
});

const at = "2026-12-20T09:30:00Z";
const ref = (id, title, available = true) => ({
  kind: "action",
  ref: id,
  title,
  url: "",
  createdBy: "alex",
  createdAt: at,
  available,
});
const answers = {
  "/work/issues/OPS-1/links": [],
  "/work/link-types": [],
  "/work/issues/OPS-1/infrastructure": {
    assets: [],
    alerts: [],
    runbooks: [],
    actions: [ref("a1", "Restart the Shop"), ref("a2", "", false)],
    deployments: [],
    development: [],
  },
  "/work/issues/OPS-1/refs": [],
  "/actions": [
    { id: "a1", name: "Restart the Shop" },
    { id: "a3", name: "Clear the Cache" },
  ],
  "/actions/a1": {
    id: "a1",
    workspaceId: "w1",
    name: "Restart the Shop",
    description: "Restarts the shop's containers, one after another.",
    version: 4,
    arguments: {},
    schema: {
      type: "object",
      properties: {
        reason: { type: "string" },
        wait: { type: "integer", default: 30 },
      },
      required: ["reason"],
      "x-wmi-order": ["reason", "wait"],
    },
  },
  "/actions/a1/run": {
    id: "j1",
    kind: "action.run",
    label: "Action: Restart the Shop",
    state: "pending",
    createdAt: at,
  },
};

await t.check("an Action is chosen by name and linked", async () => {
  const p = await t.open("related", answers);
  await p.getByText("Restart the Shop").waitFor();
  await p.getByRole("button", { name: "Add Related" }).click();
  await p.getByLabel("Kind").selectOption("action");
  await p.getByLabel("Action", { exact: true }).selectOption("a3");
  await p.getByRole("button", { name: "Link", exact: true }).click();
  await p.waitForTimeout(200);
  assert.equal(p.sent[0].to, "POST /work/issues/OPS-1/refs");
  assert.equal(p.sent[0].body.kind, "action");
  assert.equal(p.sent[0].body.ref, "a3");
  await t.shot(p, "work-related");
  await p.close();
});

await t.check("a branch is made at the Git server", async () => {
  const p = await t.open("related", {
    ...answers,
    "/work/issues/OPS-1/branches": [
      { id: "g1", name: "Shop", branch: "main" },
      { id: "g2", name: "Site", branch: "trunk" },
    ],
  });
  await p.getByRole("button", { name: "Create Branch" }).click();
  await p.getByLabel("Repository").selectOption("g2");
  await p.getByText("Starts from trunk.").waitFor();
  const name = p.getByLabel("Branch Name", { exact: true });
  assert.equal(await name.inputValue(), "OPS-1-the-shop-is-slow");
  await t.shot(p, "work-branch");
  await p.getByRole("button", { name: "Create Branch" }).click();
  await p.waitForTimeout(200);
  assert.deepEqual(p.sent[0], {
    to: "POST /work/issues/OPS-1/branches",
    body: { repository: "g2", name: "OPS-1-the-shop-is-slow" },
  });
  await p.close();
});

await t.check("without a repository the command is shown", async () => {
  const p = await t.open("related", {
    ...answers,
    "/work/issues/OPS-1/branches": [],
  });
  await p.getByRole("button", { name: "Create Branch" }).click();
  assert.equal(
    await p.getByLabel("Create Branch", { exact: true }).inputValue(),
    "git switch -c OPS-1-the-shop-is-slow",
  );
  await p.close();
});

await t.check("a linked Action runs with its inputs", async () => {
  const p = await t.open("related", answers);
  // One the reader may not see has no button.
  await p.getByText("not available to you").waitFor();
  assert.equal(await p.getByRole("button", { name: /^Run / }).count(), 1);
  await p.getByRole("button", { name: "Run Restart the Shop" }).click();
  const dialog = p.getByRole("dialog");
  const run = dialog.getByRole("button", { name: "Run", exact: true });
  await run.waitFor();
  assert.equal(await run.isDisabled(), true, "reason is required");
  await dialog.getByLabel(/reason/i).fill("Slow since noon");
  await t.shot(p, "work-related-run");
  await run.click();
  await p.waitForTimeout(200);
  assert.deepEqual(p.sent[0], {
    to: "POST /actions/a1/run",
    body: { version: 4, arguments: { reason: "Slow since noon", wait: 30 } },
  });
  await p.close();
});

await t.finish();
