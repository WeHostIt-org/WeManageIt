// The WeManageIt extension's core, without VS Code: the API, the
// definition files of a folder, and running Actions. extension.js wires
// it to commands; test/lib.test.js tests it with node --test.
"use strict";

const fs = require("node:fs");
const path = require("node:path");

const KINDS = ["action", "flow", "app", "route", "schedule", "trigger"];
const DEFAULT_WORKSPACE = "00000000-0000-4000-8000-000000000001";

class ApiError extends Error {
  constructor(status, message, body) {
    super(message);
    this.status = status;
    this.body = body;
  }
}

class Api {
  /** @param {string} url Core's address; @param {string} key an API key (wmi_…). */
  constructor(url, key, fetchImpl = globalThis.fetch) {
    if (!url || !key)
      throw new Error("Sign in to WeManageIt first (WeManageIt: Sign in)");
    this.url = url.replace(/\/+$/, "");
    this.key = key;
    this.fetch = fetchImpl;
  }

  async request(method, p, body) {
    const headers = {
      Authorization: "Bearer " + this.key,
      Accept: "application/json",
    };
    if (method !== "GET") headers["X-WMI-Request"] = "1";
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const res = await this.fetch(this.url + p, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const text = await res.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      data = text;
    }
    if (!res.ok)
      throw new ApiError(
        res.status,
        (data && data.error) || res.statusText || "HTTP " + res.status,
        data,
      );
    return data;
  }

  /** Resolves a workspace name or ID; empty is the default workspace. */
  async workspace(ref) {
    if (!ref) return DEFAULT_WORKSPACE;
    const list = await this.request("GET", "/api/workspaces");
    const w = list.find(
      (x) => x.id === ref || x.name.toLowerCase() === String(ref).toLowerCase(),
    );
    if (!w) throw new Error("No workspace named " + ref);
    return w.id;
  }
}

/** Whether a relative path is a definition file the sync owns. */
function owned(name) {
  return (
    KINDS.some((k) => name.startsWith(k + "s/")) ||
    name === "variables.yaml" ||
    /^variables\.[^/]+\.yaml$/.test(name)
  );
}

/** Reads the definition files below root as {relative/path: text}. */
function collect(root) {
  const out = {};
  const walk = (dir) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      if (e.name.startsWith(".") || e.name === "node_modules") continue;
      const full = path.join(dir, e.name);
      const rel = path.relative(root, full).split(path.sep).join("/");
      if (e.isDirectory()) walk(full);
      else if (owned(rel)) out[rel] = fs.readFileSync(full, "utf8");
    }
  };
  walk(root);
  return out;
}

/** Writes a workspace's definitions into root, removing stale owned files. */
async function pull(api, ws, root) {
  const files = await api.request(
    "GET",
    `/api/workspaces/${ws}/definitions?format=files`,
  );
  let removed = 0;
  for (const name of Object.keys(collect(root))) {
    if (!(name in files) && !name.startsWith("variables.")) {
      fs.rmSync(path.join(root, ...name.split("/")));
      removed++;
    }
  }
  for (const [name, text] of Object.entries(files)) {
    if (
      !name ||
      name.startsWith("/") ||
      name.includes("..") ||
      name.includes("\\")
    )
      throw new Error("Unsafe path from Core: " + name);
    const full = path.join(root, ...name.split("/"));
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, text);
  }
  return { written: Object.keys(files).length, removed };
}

/**
 * Deploys (or with dryRun previews) root's definitions. Problems in the
 * files come back as {problems: [{file, line, message}]} instead of
 * changes.
 */
async function push(api, ws, root, options = {}) {
  const body = {
    files: collect(root),
    env: options.env || "",
    prune: !!options.prune,
    dryRun: !!options.dryRun,
    message: options.message || "",
  };
  try {
    const out = await api.request(
      "POST",
      `/api/workspaces/${ws}/definitions`,
      body,
    );
    return { changes: out.changes || [], problems: [] };
  } catch (e) {
    if (
      e instanceof ApiError &&
      e.status === 400 &&
      e.body &&
      Array.isArray(e.body.problems)
    )
      return { changes: [], problems: e.body.problems };
    throw e;
  }
}

/** Names the Action whose script file is scriptPath, from its YAML beside it. */
function actionFor(scriptPath) {
  const dir = path.dirname(scriptPath);
  const base = path.basename(scriptPath);
  if (path.basename(dir) !== "actions") return null;
  for (const f of fs.readdirSync(dir)) {
    if (!f.endsWith(".yaml")) continue;
    const text = fs.readFileSync(path.join(dir, f), "utf8");
    const file = /^scriptFile:\s*["']?([^"'\n]+?)["']?\s*$/m.exec(text);
    const name = /^name:\s*["']?([^"'\n]+?)["']?\s*$/m.exec(text);
    if (file && name && file[1] === base) return name[1];
  }
  return null;
}

/** Runs a deployed Action by name and follows its output until it ends. */
async function runAction(
  api,
  ws,
  name,
  args,
  onOutput = () => {},
  interval = 500,
) {
  const actions = await api.request(
    "GET",
    "/api/actions?workspace=" + encodeURIComponent(ws),
  );
  const action = actions.find((a) => a.name === name);
  if (!action)
    throw new Error(
      `The Action ${name} is not deployed in this workspace; push first`,
    );
  const job = await api.request("POST", `/api/actions/${action.id}/run`, {
    version: action.version,
    arguments: args || {},
  });
  let shown = 0;
  for (;;) {
    const j = await api.request("GET", "/api/jobs/" + job.id);
    const output = j.output || "";
    if (output.length > shown) {
      onOutput(output.slice(shown));
      shown = output.length;
    }
    if (j.state !== "pending" && j.state !== "running") {
      let result;
      try {
        result = (await api.request("GET", `/api/jobs/${job.id}/details`))
          .result;
      } catch {
        result = undefined;
      }
      return { id: job.id, state: j.state, result };
    }
    await new Promise((r) => setTimeout(r, interval));
  }
}

/** One line per change, with its difference. */
function describe(changes) {
  const lines = [];
  for (const c of changes) {
    if (c.op === "unchanged") continue;
    lines.push(`${c.op.padEnd(9)} ${c.kind} ${c.name}`);
    for (const l of (c.diff || "").split("\n")) if (l) lines.push("    " + l);
    for (const n of c.notes || []) lines.push("    note: " + n);
    if (c.error) lines.push("    error: " + c.error);
  }
  return lines.length ? lines.join("\n") : "No changes";
}

module.exports = {
  Api,
  ApiError,
  KINDS,
  owned,
  collect,
  pull,
  push,
  actionFor,
  runAction,
  describe,
};
