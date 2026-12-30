// A service desk request's customer in a real browser, no Core needed (see
// harness.mjs): what a billing plugin knows about them (WMI-1873).
//
//   node tests/work-customer.mjs
import assert from "node:assert/strict";
import { src, start } from "./harness.mjs";

const t = await start({
  name: "work-customer",
  imports: `import { RequestPanel } from ${src("modules/work/ServiceDesk")};
const issue = { key: "HELP-1", requestTypeId: "r1", statusId: "s1", can: ["edit"] };`,
  pages: `{ request: () => <div style={{ maxWidth: 420 }}><RequestPanel issue={issue} /></div> }`,
});

const customer = {
  id: "u1",
  name: "Cara Example",
  customer: true,
  email: "c***@example.com",
  masked: true,
  org: "Example Co",
  requests: [{ key: "HELP-0", summary: "Old question", status: "Done" }],
  plugins: ["wemanageit.hostingplatform"],
};
const plugin = {
  plugin: "wemanageit.hostingplatform",
  name: "Hosting Platform",
  kind: "workCustomer",
  id: "",
  label: "Billing",
  connections: [{ id: "c1", name: "Connection 1" }],
};
const answers = {
  "/work/issues/HELP-1/customer": customer,
  "/work/issues/HELP-1/sla": [],
  "/work/issues/HELP-1/participants": [],
  "/work/issues/HELP-1/customer-approvals": [],
  "/plugins/contributions": [
    plugin,
    { ...plugin, plugin: "example.other", label: "Not Granted" },
  ],
  "/work/issues/HELP-1/customer/wemanageit.hostingplatform": {
    blocks: [
      {
        type: "facts",
        items: [
          { label: "Customer", value: "Cara Example" },
          { label: "Unpaid", value: "12.50 USD" },
        ],
      },
      {
        type: "table",
        title: "Services",
        columns: [
          { key: "product", label: "Product" },
          { key: "status", label: "Status", format: "status" },
          { key: "server", label: "Server" },
        ],
        rows: [{ product: "Game Server 1", status: "Active", server: "ada-1" }],
      },
    ],
  },
};

await t.check("agents see a granted plugin's customer details", async () => {
  const p = await t.open("request", answers);
  await p.getByRole("heading", { name: "Billing" }).waitFor();
  await p.getByText("12.50 USD").waitFor();
  await p.getByText("Game Server 1").first().waitFor();
  assert.equal(await p.getByText("Not Granted").count(), 0);
  await t.shot(p, "work-customer");
  await p.close();
});

await t.check("nothing is asked when no plugin is granted", async () => {
  const p = await t.open("request", {
    ...answers,
    "/work/issues/HELP-1/customer": { ...customer, plugins: [] },
  });
  await p.getByText("Old question").waitFor();
  assert.equal(await p.getByRole("heading", { name: "Billing" }).count(), 0);
  assert.equal(p.sent.length, 0);
  await p.close();
});

await t.finish();
