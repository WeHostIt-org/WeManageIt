// An item in the sidebar opens its main screen, however deep in it you are,
// in the built app with Core's API mocked.
//
//   node tests/sidebar-main-screen.mjs [dist]
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const flow = {
  id: "f1",
  name: "Nightly sync",
  description: "",
  kind: "openflow",
  version: 1,
  updatedAt: "2026-12-30T10:00:00Z",
  updatedBy: "ada",
  access: "write",
  definition: {
    summary: "Nightly sync",
    value: { modules: [] },
    schema: { type: "object", properties: {} },
  },
};
const manifest = {
  id: "example.mail",
  name: "Example Mail",
  version: "1.0.0",
  api: 1,
  publisher: "Example",
  summary: "Mailboxes.",
  category: "email",
  handlers: {},
};
const plugin = {
  id: manifest.id,
  version: "1.0.0",
  tier: "official",
  source: "official",
  sourceName: "Official",
  manifest,
  values: {},
  saved: [],
  operations: [],
  installedAt: "2026-12-30T10:00:00Z",
  updatedAt: "2026-12-30T10:00:00Z",
};

const favourites = [
  ["page", "automation/flows", undefined],
  ["view", "automation/flows", "#Flows?flow=f1"],
].map(([kind, pageKey, href], i) => ({
  id: "q" + i,
  kind,
  pageKey,
  href,
  label: href && "My Sync",
  position: i,
  createdAt: "2026-12-25T10:00:00Z",
}));
const project = {
  id: "p1",
  key: "OPS",
  name: "Operations",
  starred: true,
  can: [],
};
const app = await mockApp({
  "/me/quick-access": { items: favourites, limit: 100, recent: 5 },
  "/marketplace": {
    offers: [{ manifest, tier: "official", digest: "", operations: [] }],
    installed: [plugin],
    catalogs: [],
    notes: [],
    categories: [],
  },
  "/plugins": [plugin],
  "/addons": { version: 1, addons: [] },
  "/work/projects": [project],
  "/flows": [flow],
  "/flows/f1": flow,
  "/flows/f1/runs": [],
});
const nav = (p, name) =>
  p
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .first();
const check = async (name, run) => {
  await run();
  console.log("ok  " + name);
};

const p = await app.open("#Flows");
p.setDefaultTimeout(8000);
const main = p.locator("#main-content");
const name = main.locator(".flows-editor .form-grid input").first();
const none = main.getByText("No Flow is open.");
async function openFlow() {
  await main.locator(".actions-card", { hasText: "Nightly sync" }).click();
  await name.waitFor();
}
await check("the open page's own item closes what is open in it", async () => {
  await openFlow();
  await nav(p, "Flows").click();
  await none.waitFor();
  assert.equal(new URL(p.url()).hash, "#Flows");
  assert.equal(await nav(p, "Flows").getAttribute("aria-current"), "page");
});
await check("unsaved changes ask first", async () => {
  await openFlow();
  await name.fill("Hourly sync");
  await nav(p, "Flows").click();
  const ask = p.getByRole("alertdialog", { name: "Leave Without Saving?" });
  await ask.getByRole("button", { name: "Cancel" }).click();
  assert.equal(await name.inputValue(), "Hourly sync");
  await nav(p, "Flows").click();
  await ask.getByRole("button", { name: "Leave", exact: true }).click();
  await none.waitFor();
  assert.equal(await ask.count(), 0);
});
await check("a starred page opens its main screen too", async () => {
  await openFlow();
  await p.locator(".sidebar .qa-side-open", { hasText: "Flows" }).click();
  await none.waitFor();
});
await check("it starts at the top", async () => {
  await p.addStyleTag({ content: "#main-content{min-height:4000px}" });
  await p.evaluate(() => window.scrollTo(0, 900));
  await nav(p, "Flows").click();
  await p.waitForFunction(() => window.scrollY === 0);
});
await p.context().close();
await check(
  "a plugin open in the Marketplace closes, Back opens it",
  async () => {
    const q = await app.open("#Marketplace");
    q.setDefaultTimeout(8000);
    const list = q.getByRole("tab", { name: /^Installed/ });
    await list.click();
    await q
      .getByRole("button", { name: /Example Mail/ })
      .first()
      .click();
    await list.waitFor({ state: "detached" });
    await nav(q, "Marketplace").click();
    await list.waitFor();
    await q.goBack();
    await list.waitFor({ state: "detached" });
    await q.context().close();
  },
);
await check("a list under an open server shows again", async () => {
  const q = await app.open("#server/e1/overview");
  q.setDefaultTimeout(8000);
  await nav(q, /^Environments/).click();
  await q.locator("#main-content").getByText("edge-2").first().waitFor();
  assert.equal(new URL(q.url()).hash, "#Environments");
  await q.context().close();
});
await check("Work's items drop what the address had open", async () => {
  const q = await app.open("#Work%20projects?q=x");
  q.setDefaultTimeout(8000);
  await nav(q, "Projects").click();
  await q.waitForFunction(() => location.hash === "#Work%20projects");
  await q.getByRole("button", { name: "Operations" }).first().click();
  await q.waitForFunction(() => location.hash.startsWith("#work-project/OPS"));
  await q.context().close();
});
await app.close();
console.log("All sidebar main screen checks passed.");
