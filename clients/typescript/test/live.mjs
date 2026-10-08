// Live check against a disposable WeManageIt workspace: set WMI_URL and an
// administrator's WMI_API_KEY. Run with `npm run test:live` after a build.
import assert from "node:assert/strict";
import { WeManageIt, WeManageItError } from "../dist/index.js";

const url = process.env.WMI_URL,
  apiKey = process.env.WMI_API_KEY;
if (!url || !apiKey) throw new Error("Set WMI_URL and WMI_API_KEY");
const wmi = new WeManageIt({ url, apiKey });

const me = await wmi.request("GET", "/api/me");
assert.equal(me.role, "admin");
const env = await wmi.createEnvironment({
  name: "ts-client",
  endpoint: "unix:///var/run/docker.sock",
  tags: ["typescript"],
});
assert.ok(env.id);
const listed = await wmi.listEnvironments();
assert.ok(listed.some((e) => e.id === env.id));
const stack = await wmi.createOrImportStack({
  environmentId: env.id,
  name: "ts-web",
  definition: "services:\n  web:\n    image: nginx:alpine\n",
});
const page = await wmi.listResources({ kind: "stack", q: "ts-web" });
assert.equal(page.total, 1);
const found = await wmi.searchWorkspace({ q: "ts-client" });
assert.ok(found.results.some((r) => r.name === "ts-client"));
// Queued operations return executions to wait for. The validate needs
// docker on Core, so it may fail here; it must still finish.
const job = await wmi.queueComposeAction(stack.id, "validate");
const done = await wmi.waitForJob(job.id, { intervalMs: 200, timeoutSeconds: 120 });
assert.ok(["succeeded", "failed"].includes(done.state));
await assert.rejects(wmi.forgetEnvironment("00000000-0000-0000-0000-000000000000"), (e) => {
  assert.ok(e instanceof WeManageItError);
  return e.status === 404;
});
await wmi.request("DELETE", `/api/stacks/${stack.id}`);
await wmi.forgetEnvironment(env.id);
console.log("TypeScript client live checks passed: identity, environments, stacks, resources, search, executions and errors.");
