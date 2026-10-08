import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { WeManageIt, WeManageItError, routes } from "../dist/index.js";

// A recording server standing in for Core.
const seen = [];
let jobPolls = 0;
const server = http.createServer((req, res) => {
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", () => {
    seen.push({ method: req.method, url: req.url, headers: req.headers, body });
    res.setHeader("Content-Type", "application/json");
    if (req.headers.authorization !== "Bearer wmi_test") {
      res.writeHead(401);
      return res.end('{"error":"Authentication required"}');
    }
    if (req.url.startsWith("/api/jobs/j1")) {
      jobPolls++;
      return res.end(
        JSON.stringify({ id: "j1", state: jobPolls < 3 ? "running" : "succeeded" }),
      );
    }
    if (req.url === "/api/stacks/missing/deploy") {
      res.writeHead(404);
      return res.end('{"error":"Stack not found"}');
    }
    if (req.method === "POST" && req.url.endsWith("/deploy")) {
      res.writeHead(202);
      return res.end('{"id":"j1","state":"pending"}');
    }
    res.end(JSON.stringify([{ id: "e1", name: "local" }]));
  });
});
let url;
before(async () => {
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  url = `http://127.0.0.1:${server.address().port}/`;
});
after(() => server.close());

test("every catalog operation is a method", () => {
  const client = new WeManageIt({ url: "https://example.org", apiKey: "k" });
  assert.ok(Object.keys(routes).length > 100);
  for (const name of Object.keys(routes))
    assert.equal(typeof client[name], "function", name);
});

test("reads with the API key and query parameters", async () => {
  const wmi = new WeManageIt({ url, apiKey: "wmi_test" });
  const envs = await wmi.listEnvironments();
  assert.deepEqual(envs, [{ id: "e1", name: "local" }]);
  await wmi.listResources({ kind: "stack", limit: 5, tag: undefined });
  const last = seen.at(-1);
  assert.equal(last.url, "/api/resources?kind=stack&limit=5");
  assert.equal(last.headers["x-wmi-request"], undefined);
});

test("mutations send the request header, path parameters and body", async () => {
  const wmi = new WeManageIt({ url, apiKey: "wmi_test" });
  const job = await wmi.queueComposeAction("a b/c", "deploy", {
    services: ["web"],
  });
  assert.equal(job.id, "j1");
  const last = seen.at(-1);
  assert.equal(last.url, "/api/stacks/a%20b%2Fc/deploy");
  assert.equal(last.headers["x-wmi-request"], "1");
  assert.deepEqual(JSON.parse(last.body), { services: ["web"] });
});

test("waits for executions", async () => {
  const wmi = new WeManageIt({ url, apiKey: "wmi_test" });
  const done = await wmi.waitForJob("j1", { intervalMs: 10 });
  assert.equal(done.state, "succeeded");
  assert.equal(jobPolls, 3);
});

test("errors carry the status and message", async () => {
  const wmi = new WeManageIt({ url, apiKey: "wmi_test" });
  await assert.rejects(wmi.queueComposeAction("missing", "deploy"), (e) => {
    assert.ok(e instanceof WeManageItError);
    assert.equal(e.status, 404);
    assert.equal(e.message, "Stack not found");
    return true;
  });
  const anonymous = new WeManageIt({ url, apiKey: "wrong" });
  await assert.rejects(anonymous.listEnvironments(), /Authentication required/);
  assert.throws(() => new WeManageIt({ url: "ftp://x", apiKey: "k" }));
});
