import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Flows against the real server with Deno (set DENO_BIN for the server):
// building a graph with the insert points, an inline script, an Action and
// a loop, inputs from expressions, grouping, duplicating, deleting and
// moving steps, a sticky note, saving, a test run and a run with step
// states and results, importing OpenFlow YAML, expanding a subflow, the
// workspace catalog, Schedules and the phone layout.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({ path: `${dir}/flows-${name}.png`, fullPage: true });
}
async function post(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const graph = () => page.getByRole("region", { name: "Flow graph" });
const panel = (id) => page.getByRole("complementary", { name: "Step " + id });
async function addStep(insertLabel, type, scope = graph()) {
  await scope.getByRole("button", { name: insertLabel }).click();
  await page
    .locator("dialog", { hasText: "Add a step" })
    .getByRole("button", { name: type, exact: true })
    .click();
}
async function expression(step, input, expr) {
  const group = panel(step).getByRole("group", { name: input, exact: true });
  await group.getByLabel(input + " kind").selectOption("javascript");
  await group.getByLabel(input + " expression").fill(expr);
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("flow-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-flows-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await post("/api/actions", {
    name: "double",
    script: "export function main(n: number) {\n  return n * 2;\n}\n",
  });
  await post("/api/flows", {
    name: "helper",
    definition: {
      value: {
        modules: [
          {
            id: "inner",
            summary: "Inside the helper",
            value: { type: "identity" },
          },
        ],
      },
    },
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");
  // New Flow makes a Builder Flow; this test builds an Outline Flow.
  await page.getByRole("button", { name: "New Flow options" }).first().click();
  await page.getByRole("menuitem", { name: /Outline Flow/ }).click();
  await page.getByLabel(fieldLabel("Name")).fill("pipeline");

  // a: an inline script whose main takes x, from an expression.
  await addStep("Add the first step", "Script");
  await expect(panel("a")).toBeVisible();
  await panel("a").getByLabel("Summary").fill("Add one");
  await panel("a").locator(".monaco-editor .view-lines").click();
  await page.keyboard.press("Control+A");
  // One line: Monaco auto-closes and indents multi-line text typed in.
  await page.keyboard.insertText(
    "export function main(x: number) { return x + 1; }",
  );
  await expect(
    panel("a").getByRole("group", { name: "x", exact: true }),
  ).toBeVisible({ timeout: 15000 });
  await expression("a", "x", "flow_input.count ?? 2");
  // b: the Action, reading a's result.
  await addStep("Add a step after a", "Action");
  await panel("b").getByLabel(fieldLabel("Action")).selectOption("double");
  await expect(
    panel("b").getByRole("group", { name: "n", exact: true }),
  ).toBeVisible({ timeout: 15000 });
  await expression("b", "n", "results.a");
  // c: a for loop with a step inside.
  await addStep("Add a step after b", "For loop");
  await panel("c").getByLabel("Iterate over expression").fill("[1, 2, 3]");
  await addStep(
    "Add the first step",
    "Pass through",
    graph().getByRole("group", { name: "c: Loop body" }),
  );
  await expect(graph()).toContainText("for each in [1, 2, 3]");

  // Several steps at once: group, duplicate, delete, move.
  await graph()
    .getByRole("button", { name: /^Step a:/ })
    .click();
  await graph()
    .getByRole("button", { name: /^Step b:/ })
    .click({ modifiers: ["Control"] });
  await expect(
    page.getByRole("toolbar", { name: "Selected steps" }),
  ).toContainText("2 selected");
  await page.getByRole("button", { name: "Group", exact: true }).click();
  const group = graph().getByRole("group", { name: "Group Group of a, b" });
  await expect(group).toBeVisible();
  await group
    .getByRole("button", { name: "Group of a, b", exact: true })
    .click();
  await expect(group).toContainText("2 steps");
  await expect(group.getByRole("button", { name: /^Step a:/ })).toHaveCount(0);
  await group
    .getByRole("button", { name: "Group of a, b", exact: true })
    .click();
  await graph()
    .getByRole("button", { name: /^Step c:/ })
    .click();
  await page.getByRole("button", { name: "Duplicate" }).click();
  await expect(
    graph().getByRole("button", { name: /^Step c_2:/ }),
  ).toBeVisible();
  await expect(
    graph().getByRole("button", { name: /^Step d_2:/ }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Delete", exact: true })
    .first()
    .click();
  await expect(graph().getByRole("button", { name: /^Step c_2:/ })).toHaveCount(
    0,
  );
  await graph()
    .getByRole("button", { name: /^Step c:/ })
    .click();
  await page.getByRole("button", { name: "Move up" }).click();
  await page.getByRole("button", { name: "Move down" }).click();
  // A sticky note with Markdown.
  await page.getByRole("button", { name: "Add note" }).first().click();
  const note = graph().getByRole("note", { name: "Sticky note" });
  await note.getByRole("button", { name: "Edit" }).click();
  await note.getByLabel("Note text").fill("**Remember** to test");
  await note.getByRole("button", { name: "Done" }).click();
  await expect(note.locator("strong")).toHaveText("Remember");
  await shot("editor");

  await page.getByRole("button", { name: "Create" }).click();
  await expect(page.getByText("Flow saved.")).toBeVisible();
  await expect(page.getByLabel("Flow status")).toContainText("Version 1");

  // A test run: the graph shows each step's state, and steps their results.
  await page.getByRole("button", { name: "Test", exact: true }).click();
  await page
    .locator("dialog", { hasText: "Test pipeline" })
    .getByRole("button", { name: "Test", exact: true })
    .click();
  const runGraph = page.getByRole("region", { name: "Run graph" });
  const runRegion = page.getByRole("region", { name: "Run", exact: true });
  await expect(runRegion).toContainText(/succeeded|failed/, {
    timeout: 90000,
  });
  if (
    /failed/.test((await runRegion.locator("p").first().textContent()) ?? "")
  ) {
    await runGraph
      .getByRole("button", { name: /failed/ })
      .first()
      .click();
    const why = await page
      .getByRole("complementary", { name: /^Run of step/ })
      .textContent();
    await runRegion.getByRole("button", { name: "View output" }).click();
    const output = await page.locator("dialog").last().textContent();
    const flows = await (await page.request.get(base + "/api/flows")).json();
    const saved = await (
      await page.request.get(
        base + "/api/flows/" + flows.find((f) => f.name === "pipeline").id,
      )
    ).json();
    throw new Error(
      "The test run failed: " +
        why +
        "\n" +
        output +
        "\nScript: " +
        JSON.stringify(saved.definition.value.modules[0].value.content),
    );
  }
  await expect(
    runGraph.getByRole("button", { name: /^Step b: Action, .*succeeded/ }),
  ).toBeVisible({ timeout: 90000 });
  await expect(
    page.getByRole("region", { name: "Run", exact: true }),
  ).toContainText("succeeded", { timeout: 90000 });
  await runGraph.getByRole("button", { name: /^Step b:/ }).click();
  await expect(
    page.getByRole("complementary", { name: "Run of step b" }),
  ).toContainText("6");
  await expect(
    runGraph.getByRole("button", { name: /^Step d:/ }),
  ).toContainText("×3");
  await shot("run");
  // A run of the saved version.
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await page
    .locator("dialog", { hasText: "Run pipeline" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  await expect(
    page.getByRole("region", { name: "Run", exact: true }),
  ).toContainText("succeeded", { timeout: 90000 });
  await expect(
    page.getByRole("table", { name: "Flow runs" }).locator("tbody tr"),
  ).toHaveCount(2);
  await expect(page.getByRole("table", { name: "Flow runs" })).toContainText(
    "version 1",
  );
  await expect(page.getByRole("table", { name: "Flow runs" })).toContainText(
    "test",
  );

  // Import OpenFlow YAML with a branch and a subflow, then expand it.
  await page.getByRole("tab", { name: "Flow", exact: true }).click();
  await page.getByRole("button", { name: "Import" }).click();
  await page
    .getByLabel("OpenFlow (JSON or YAML)")
    .fill(
      [
        "summary: imported",
        "value:",
        "  modules:",
        "    - id: pick",
        "      value:",
        "        type: branchone",
        "        branches:",
        "          - summary: big",
        "            expr: flow_input.count > 10",
        "            modules: []",
        "        default:",
        "          - id: sub",
        "            value:",
        "              type: flow",
        "              path: helper",
      ].join("\n"),
    );
  await page
    .locator("dialog", { hasText: "Import an OpenFlow document" })
    .getByRole("button", { name: "Import" })
    .click();
  await expect(page.getByText("Imported. Save to keep it.")).toBeVisible();
  await expect(
    graph().getByRole("group", { name: "pick: Default" }),
  ).toBeVisible();
  await graph().getByRole("button", { name: "Expand" }).click();
  await expect(
    graph().getByRole("button", { name: /^Step inner:/ }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved version 2.")).toBeVisible();

  // The workspace catalog lists Flows, and the inspector draws them.
  await nav("Workspace Home");
  await page.getByLabel("Type").selectOption("flow");
  await page
    .getByRole("button", { name: /pipeline/ })
    .first()
    .click();
  await expect(
    page
      .locator("dialog", { hasText: "Flow: pipeline" })
      .getByRole("region", { name: "Run graph" }),
  ).toContainText("pick");
  await page
    .locator("dialog", { hasText: "Flow: pipeline" })
    .getByRole("button", { name: "Close dialog" })
    .click();
  // Schedules can run a Flow.
  await nav("Schedules");
  await page.getByRole("button", { name: "New Schedule" }).first().click();
  const runs = page
    .locator("dialog", { hasText: "New Schedule" })
    .getByLabel("Runs");
  await expect(runs.locator("optgroup[label=Flows] option")).toHaveText([
    "helper",
    "pipeline",
  ]);

  // Phone layout.
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => (location.hash = "Flows"));
  await page.getByRole("button", { name: /pipeline/ }).click();
  await expect(graph()).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Flows overflow on mobile: " +
      (await page.evaluate(() =>
        [...document.querySelectorAll("main *")]
          .filter(
            (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
          )
          .slice(0, 6)
          .map(
            (e) =>
              `${e.tagName}.${e.className} ${Math.round(e.getBoundingClientRect().right)}`,
          )
          .join(", "),
      )),
  );
  assert.deepEqual(errors, []);
  console.log(
    "Flows browser checks passed: graph building with insert points, inline script, Action and loop steps, expression inputs, grouping and collapsing, duplicating, deleting and moving, a Markdown note, saving, a test run and a run with step states and results, OpenFlow YAML import, subflow expansion, the workspace catalog and inspector, Schedules, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
