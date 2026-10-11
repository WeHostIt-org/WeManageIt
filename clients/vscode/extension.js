// WeManageIt for VS Code: edit workspace definitions with schemas, check
// them as you save, pull and push them, and run Actions from their scripts.
"use strict";

const vscode = require("vscode");
const path = require("node:path");
const lib = require("./lib");

let output;
let diagnostics;

function settings() {
  const c = vscode.workspace.getConfiguration("wemanageit");
  return {
    url: c.get("url"),
    workspace: c.get("workspace"),
    env: c.get("environment"),
    validateOnSave: c.get("validateOnSave"),
  };
}

function root() {
  const folder =
    vscode.workspace.workspaceFolders && vscode.workspace.workspaceFolders[0];
  if (!folder) throw new Error("Open the folder with your definitions first");
  return folder.uri.fsPath;
}

async function api(context) {
  return new lib.Api(
    settings().url,
    await context.secrets.get("wemanageit.apiKey"),
  );
}

/** Shows problems from Core in the Problems panel. */
function report(problems, base) {
  diagnostics.clear();
  const byFile = new Map();
  for (const p of problems) {
    const uri = vscode.Uri.file(path.join(base, ...String(p.file).split("/")));
    const line = Math.max(0, (p.line || 1) - 1);
    const d = new vscode.Diagnostic(
      new vscode.Range(line, 0, line, 200),
      p.message,
      vscode.DiagnosticSeverity.Error,
    );
    d.source = "WeManageIt";
    byFile.set(uri.toString(), [...(byFile.get(uri.toString()) || []), d]);
  }
  for (const [uri, list] of byFile)
    diagnostics.set(vscode.Uri.parse(uri), list);
}

async function sync(context, dryRun) {
  const base = root();
  const s = settings();
  const client = await api(context);
  const ws = await client.workspace(s.workspace);
  let message = "";
  if (!dryRun) {
    message = await vscode.window.showInputBox({
      prompt: "Deploy message",
      placeHolder: "What changed",
    });
    if (message === undefined) return;
  }
  const res = await lib.push(client, ws, base, { env: s.env, dryRun, message });
  report(res.problems, base);
  if (res.problems.length) {
    vscode.window.showErrorMessage(
      `WeManageIt: ${res.problems.length} problems in the definitions`,
    );
    return;
  }
  output.appendLine(lib.describe(res.changes));
  output.show(true);
  const failed = res.changes.filter((c) => c.error).length;
  if (failed)
    vscode.window.showErrorMessage(`WeManageIt: ${failed} changes failed`);
  else if (!dryRun)
    vscode.window.showInformationMessage("WeManageIt: deployed");
}

function command(context, name, fn) {
  context.subscriptions.push(
    vscode.commands.registerCommand(name, async (...args) => {
      try {
        await fn(...args);
      } catch (e) {
        vscode.window.showErrorMessage("WeManageIt: " + e.message);
      }
    }),
  );
}

function activate(context) {
  output = vscode.window.createOutputChannel("WeManageIt");
  diagnostics = vscode.languages.createDiagnosticCollection("wemanageit");
  context.subscriptions.push(output, diagnostics);

  command(context, "wemanageit.signIn", async () => {
    const url = await vscode.window.showInputBox({
      prompt: "WeManageIt address",
      value: settings().url || "https://",
    });
    if (!url) return;
    const key = await vscode.window.showInputBox({
      prompt: "API key (wmi_…)",
      password: true,
    });
    if (!key) return;
    await new lib.Api(url, key).request("GET", "/api/workspaces");
    await vscode.workspace
      .getConfiguration("wemanageit")
      .update("url", url, vscode.ConfigurationTarget.Global);
    await context.secrets.store("wemanageit.apiKey", key);
    vscode.window.showInformationMessage("WeManageIt: signed in to " + url);
  });
  command(context, "wemanageit.pull", async () => {
    const client = await api(context);
    const res = await lib.pull(
      client,
      await client.workspace(settings().workspace),
      root(),
    );
    vscode.window.showInformationMessage(
      `WeManageIt: pulled ${res.written} files (${res.removed} removed)`,
    );
  });
  command(context, "wemanageit.diff", () => sync(context, true));
  command(context, "wemanageit.push", () => sync(context, false));
  command(context, "wemanageit.runAction", async (uri) => {
    const file =
      (uri && uri.fsPath) ||
      (vscode.window.activeTextEditor &&
        vscode.window.activeTextEditor.document.uri.fsPath);
    const name = file && lib.actionFor(file);
    if (!name)
      throw new Error(
        "Open an Action's script (actions/<name>.<ext> beside its YAML)",
      );
    const raw = await vscode.window.showInputBox({
      prompt: `Arguments of ${name} (JSON)`,
      value: "{}",
    });
    if (raw === undefined) return;
    const client = await api(context);
    output.show(true);
    output.appendLine(`Running ${name}…`);
    const res = await lib.runAction(
      client,
      await client.workspace(settings().workspace),
      name,
      JSON.parse(raw),
      (t) => output.append(t),
    );
    output.appendLine(`\n${name}: ${res.state}`);
    if (res.result !== undefined)
      output.appendLine(JSON.stringify(res.result, null, 2));
  });
  context.subscriptions.push(
    vscode.workspace.onDidSaveTextDocument(async (doc) => {
      if (!settings().validateOnSave || !vscode.workspace.workspaceFolders)
        return;
      const rel = path
        .relative(root(), doc.uri.fsPath)
        .split(path.sep)
        .join("/");
      if (!lib.owned(rel) && !rel.startsWith("actions/")) return;
      try {
        const client = await api(context);
        const res = await lib.push(
          client,
          await client.workspace(settings().workspace),
          root(),
          { env: settings().env, dryRun: true },
        );
        report(
          res.problems.concat(
            res.changes
              .filter((c) => c.error)
              .map((c) => ({
                file: `${c.kind}s/${c.name}.yaml`,
                message: c.error,
              })),
          ),
          root(),
        );
      } catch {
        // Not signed in or offline: nothing to show.
      }
    }),
  );
}

function deactivate() {}

module.exports = { activate, deactivate };
