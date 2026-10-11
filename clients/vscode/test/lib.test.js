"use strict";

const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const http = require("node:http");
const Module = require("node:module");
const lib = require("../lib");

const WS = "00000000-0000-4000-8000-000000000001";

function server(handler) {
  return new Promise((resolve) => {
    const s = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () =>
        handler(req, body ? JSON.parse(body) : undefined, (code, data) => {
          res.writeHead(code, { "Content-Type": "application/json" });
          res.end(JSON.stringify(data));
        }),
      );
    });
    s.listen(0, "127.0.0.1", () => resolve(s));
  });
}

function tmp() {
  return fs.mkdtempSync(path.join(os.tmpdir(), "wmi-vscode-"));
}

test("pull writes definitions and removes stale ones", async () => {
  const s = await server((req, body, reply) => {
    assert.strictEqual(req.headers.authorization, "Bearer wmi_key");
    reply(200, {
      "actions/hello.yaml": "name: hello\nscriptFile: hello.ts\n",
      "actions/hello.ts": "export function main() {}\n",
      "flows/f.yaml": "name: f\n",
    });
  });
  const root = tmp();
  fs.mkdirSync(path.join(root, "flows"));
  fs.writeFileSync(path.join(root, "flows", "stale.yaml"), "name: stale\n");
  fs.writeFileSync(path.join(root, "README.md"), "mine");
  const api = new lib.Api(`http://127.0.0.1:${s.address().port}/`, "wmi_key");
  const res = await lib.pull(api, WS, root);
  assert.deepStrictEqual(res, { written: 3, removed: 1 });
  assert.ok(fs.existsSync(path.join(root, "actions", "hello.ts")));
  assert.ok(!fs.existsSync(path.join(root, "flows", "stale.yaml")));
  assert.strictEqual(
    fs.readFileSync(path.join(root, "README.md"), "utf8"),
    "mine",
  );
  assert.strictEqual(
    lib.actionFor(path.join(root, "actions", "hello.ts")),
    "hello",
  );
  s.close();
});

test("push sends owned files and returns changes or problems", async () => {
  let sent;
  const s = await server((req, body, reply) => {
    sent = { headers: req.headers, body };
    if (body.files["flows/bad.yaml"])
      return reply(400, {
        error: "The definitions have problems",
        problems: [
          {
            file: "flows/bad.yaml",
            line: 2,
            message: "bogus is not a setting of a flow",
          },
        ],
      });
    reply(200, {
      changes: [
        { kind: "flow", name: "f", op: "create", diff: "+ name: f\n" },
        { kind: "action", name: "a", op: "unchanged" },
      ],
    });
  });
  const root = tmp();
  fs.mkdirSync(path.join(root, "flows"));
  fs.mkdirSync(path.join(root, "node_modules"));
  fs.writeFileSync(path.join(root, "flows", "f.yaml"), "name: f\n");
  fs.writeFileSync(path.join(root, "variables.prod.yaml"), "X:\n  value: 1\n");
  fs.writeFileSync(path.join(root, "notes.txt"), "not a definition");
  const api = new lib.Api(`http://127.0.0.1:${s.address().port}`, "wmi_key");
  let res = await lib.push(api, WS, root, { env: "prod", dryRun: true });
  assert.strictEqual(sent.headers["x-wmi-request"], "1");
  assert.deepStrictEqual(Object.keys(sent.body.files).sort(), [
    "flows/f.yaml",
    "variables.prod.yaml",
  ]);
  assert.strictEqual(sent.body.env, "prod");
  assert.strictEqual(
    lib.describe(res.changes),
    "create    flow f\n    + name: f",
  );
  fs.writeFileSync(
    path.join(root, "flows", "bad.yaml"),
    "name: bad\nbogus: 1\n",
  );
  res = await lib.push(api, WS, root, {});
  assert.deepStrictEqual(res.problems, [
    {
      file: "flows/bad.yaml",
      line: 2,
      message: "bogus is not a setting of a flow",
    },
  ]);
  s.close();
});

test("runAction follows the run to its result", async () => {
  let polls = 0;
  const s = await server((req, body, reply) => {
    if (req.url.startsWith("/api/actions?"))
      return reply(200, [{ id: "a1", name: "hello", version: 4 }]);
    if (req.url === "/api/actions/a1/run") {
      assert.deepStrictEqual(body, { version: 4, arguments: { name: "Ana" } });
      return reply(202, { id: "j1" });
    }
    if (req.url === "/api/jobs/j1") {
      polls++;
      return reply(
        200,
        polls < 2
          ? { state: "running", output: "start\n" }
          : { state: "succeeded", output: "start\ndone\n" },
      );
    }
    if (req.url === "/api/jobs/j1/details")
      return reply(200, { result: { greeting: "Hello, Ana" } });
    reply(404, { error: "Not found" });
  });
  const api = new lib.Api(`http://127.0.0.1:${s.address().port}`, "wmi_key");
  let out = "";
  const res = await lib.runAction(
    api,
    WS,
    "hello",
    { name: "Ana" },
    (t) => (out += t),
    10,
  );
  assert.deepStrictEqual(res, {
    id: "j1",
    state: "succeeded",
    result: { greeting: "Hello, Ana" },
  });
  assert.strictEqual(out, "start\ndone\n");
  await assert.rejects(lib.runAction(api, WS, "missing"), /not deployed/);
  await assert.rejects(
    api.request("GET", "/nope"),
    (e) => e.status === 404 && e.message === "Not found",
  );
  s.close();
});

test("the extension registers its commands", () => {
  const registered = [];
  const fake = {
    window: {
      createOutputChannel: () => ({
        appendLine() {},
        append() {},
        show() {},
        dispose() {},
      }),
      showErrorMessage() {},
      showInformationMessage() {},
    },
    languages: {
      createDiagnosticCollection: () => ({
        clear() {},
        set() {},
        dispose() {},
      }),
    },
    commands: {
      registerCommand: (name) => (registered.push(name), { dispose() {} }),
    },
    workspace: {
      getConfiguration: () => ({ get: () => undefined }),
      onDidSaveTextDocument: () => ({ dispose() {} }),
    },
  };
  const load = Module._load;
  Module._load = function (request, ...rest) {
    return request === "vscode" ? fake : load.call(this, request, ...rest);
  };
  try {
    const ext = require("../extension");
    ext.activate({
      subscriptions: [],
      secrets: { get: async () => undefined },
    });
  } finally {
    Module._load = load;
  }
  const pkg = require("../package.json");
  assert.deepStrictEqual(
    registered.sort(),
    pkg.contributes.commands.map((c) => c.command).sort(),
  );
  for (const v of pkg.contributes.yamlValidation)
    assert.ok(fs.existsSync(path.join(__dirname, "..", v.url)), v.url);
});
