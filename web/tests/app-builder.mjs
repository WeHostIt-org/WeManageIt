import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel, openArea, createWorkspace } from "./support.mjs";

// The app builder against the real server with Deno: components dragged and
// clicked onto a page, moved, resized and put in a card, a script's rows in
// a table that follows a filter, a button that runs another script, state,
// styles, a React component of one's own, a deployed app a member uses, its
// reports, and the app a workspace opens with.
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
async function shot(p, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await p.screenshot({
      path: `${dir}/app-builder-${name}.png`,
      fullPage: true,
    });
}
async function call(p, path, data, method = "POST") {
  const res = await p.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
page.setDefaultTimeout(15000);
const problems = [];
page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("builder-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-builder-password-2026");
  await createWorkspace(page);
  const workspace = (await call(page, "/api/workspaces", null, "GET"))[0].id;
  await call(page, "/api/users", {
    username: "builder-member",
    password: "builder-member-password-2026",
    role: "operator",
  });
  await call(page, `/api/workspaces/${workspace}/invitations`, {
    username: "builder-member",
    role: "viewer",
  });
  await call(page, "/api/actions", {
    workspaceId: workspace,
    name: "Get Orders",
    script: `const orders = [
  { id: 1042, customer: "Fern Studio", status: "Open", total: 120 },
  { id: 1039, customer: "Oak and Co", status: "Open", total: 45 },
  { id: 1031, customer: "Harbor Games", status: "Shipped", total: 78 },
];
export function main(status: string = "") {
  return orders.filter((o) => !status || o.status === status);
}
`,
  });
  await call(page, "/api/actions", {
    workspaceId: workspace,
    name: "Mark Shipped",
    script: `export function main(id: number) {
  return { shipped: id };
}
`,
  });

  await openArea(page, "Automation");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Apps", exact: true })
    .click();
  await page.getByRole("button", { name: "New App" }).first().click();
  const dialog = page.locator("dialog", { hasText: "New App" });
  await dialog.getByLabel("App name").fill("Orders");
  await dialog.getByRole("button", { name: "Create App" }).click();
  await expect(
    page.getByRole("heading", { name: "Orders", level: 1 }),
  ).toBeVisible();
  const canvas = page.frameLocator(".va-canvas iframe");
  await expect(canvas.locator(".wv-app.editing")).toBeVisible({
    timeout: 60000,
  });
  const palette = page.getByRole("group", { name: "Components to add" });
  const side = page.getByRole("complementary", {
    name: "Settings of the page",
  });
  const dock = page.getByRole("region", { name: "Data" });
  const add = (name) =>
    palette.getByRole("button", { name, exact: true }).click();
  const at = async (id) => canvas.locator("#" + id).boundingBox();
  async function drag(from, to) {
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, {
      steps: 4,
    });
    await page.mouse.move(to.x, to.y, { steps: 6 });
    await page.mouse.up();
  }
  const middle = (b) => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 });
  const rename = async (from, to) => {
    await expect(side.getByLabel("Name", { exact: true })).toHaveValue(from);
    await side.getByLabel("Name", { exact: true }).fill(to);
    await page.keyboard.press("Enter");
    await expect(side.getByLabel("Name", { exact: true })).toHaveValue(to);
  };

  const wide = () =>
    page.evaluate(() => {
      const d = document.documentElement;
      return d.scrollWidth - d.clientWidth;
    });
  assert.equal(await wide(), 0, "the builder fits the window");

  // A click adds a component below the others; the first is a title.
  await add("Text");
  await expect(canvas.locator("#text1")).toBeVisible();
  await side
    .getByLabel("Text", { exact: true })
    .last()
    .fill("Orders for {{user.username}}");
  await expect(canvas.locator("#text1 .wv-text")).toHaveText(
    "Orders for builder-admin",
  );
  await add("Select");
  await rename("select1", "statusFilter");
  await side
    .getByLabel("Options", { exact: true })
    .last()
    .fill("Open\nShipped");
  await add("Table");
  await rename("table1", "ordersTable");

  // A dragged component lands where it is let go.
  const frame = await page.locator(".va-canvas iframe").boundingBox();
  const card = palette.getByRole("button", { name: "Card", exact: true });
  await card.scrollIntoViewIfNeeded();
  await drag(middle(await card.boundingBox()), {
    x: frame.x + frame.width * 0.75,
    y: frame.y + 40,
  });
  await expect(canvas.locator("#card1")).toBeVisible();
  await shot(page, "first");
  assert.ok(
    (await at("card1")).x > frame.x + frame.width * 0.4,
    "the card is on the right",
  );

  // A query fills the table and follows the filter.
  await dock.getByRole("button", { name: "New Query" }).click();
  await dock.getByLabel("Name", { exact: true }).fill("getOrders");
  await page.keyboard.press("Enter");
  await dock
    .getByLabel("Script", { exact: true })
    .selectOption({ label: "Get Orders" });
  await dock.getByRole("button", { name: "Use a Formula for status" }).click();
  await dock.getByRole("combobox", { name: "status" }).fill("statusF");
  await dock.getByRole("option", { name: "statusFilter.value" }).click();
  await dock.getByRole("button", { name: "Run" }).click();
  await expect(dock.getByRole("status")).toContainText("3 rows", {
    timeout: 60000,
  });
  await canvas.locator("#ordersTable").click();
  await side
    .getByRole("button", { name: "Use a Formula for Rows", exact: true })
    .click();
  await side
    .getByRole("combobox", { name: "Rows", exact: true })
    .fill("getOrders.result");
  await expect(canvas.locator("#ordersTable")).toContainText("Fern Studio");
  await expect(side).toContainText("Follows the query getOrders");
  await shot(page, "bound");
  // Going without a query's answer, a formula says what is wrong.
  await side
    .getByRole("combobox", { name: "Rows", exact: true })
    .fill("getOrders.");
  await expect(side.locator(".va-problem")).toContainText("Unexpected");
  await side
    .getByRole("combobox", { name: "Rows", exact: true })
    .fill("getOrders.result");
  await expect(canvas.locator("#ordersTable")).toContainText("Fern Studio");

  // Try It: the filter's value is an input of the query, which runs again.
  await page.getByRole("button", { name: "Try It" }).click();
  await canvas.getByLabel("Label").selectOption("Shipped");
  await expect(dock.getByRole("status")).toContainText("1 row", {
    timeout: 60000,
  });
  await expect(canvas.locator("#ordersTable")).not.toContainText("Fern Studio");
  await expect(canvas.locator("#ordersTable")).toContainText("Harbor Games");
  await canvas.locator("#ordersTable tbody tr").first().click();
  await side.getByRole("tab", { name: "State" }).click();
  const state = side.getByRole("region", { name: "Components" });
  await state.locator("summary", { hasText: "ordersTable" }).click();
  await state.locator("summary", { hasText: "selected" }).first().click();
  await expect(state).toContainText('"Harbor Games"');
  await side.getByLabel("Name of a new state value").fill("shipped");
  await side.getByRole("button", { name: "Add State" }).click();
  await side.getByLabel("Start value of shipped").fill("0");
  await shot(page, "state");
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await side.getByRole("tab", { name: "Component" }).click();

  // A button inside the card runs a second query with the chosen row, then
  // changes state and reads the list again.
  await dock.getByRole("button", { name: "New Query" }).click();
  await dock.getByLabel("Name", { exact: true }).fill("markShipped");
  await page.keyboard.press("Enter");
  await dock
    .getByLabel("Script", { exact: true })
    .selectOption({ label: "Mark Shipped" });
  await dock.getByLabel("When", { exact: true }).selectOption("asked");
  await dock.getByRole("button", { name: "Use a Formula for id" }).click();
  await dock
    .getByRole("combobox", { name: "id" })
    .fill("ordersTable.selected.id");
  await dock.getByText("Afterwards").click();
  const works = dock.getByRole("region", { name: "When It Works" });
  await works.getByRole("button", { name: "Add Step" }).click();
  await works.getByLabel("What it does").selectOption("state");
  await works.getByLabel("State", { exact: true }).fill("shipped");
  await works.getByRole("button", { name: "Use a Formula for Value" }).click();
  await works
    .getByRole("combobox", { name: "Value" })
    .fill("markShipped.result.shipped");
  await canvas.locator("#card1").click({ position: { x: 60, y: 60 } });
  await add("Button");
  await side.getByLabel("Name", { exact: true }).waitFor();
  await expect(canvas.locator("#card1 #button1")).toBeVisible();
  await side.getByRole("tab", { name: "Events" }).click();
  const click = side.getByRole("region", { name: /When it is clicked/ });
  await click.getByRole("button", { name: "Add Step" }).click();
  await click.getByLabel("Query", { exact: true }).selectOption("markShipped");
  await add("Statistic");
  await expect(side.getByLabel("Name", { exact: true })).toHaveValue(
    "statistic1",
  );
  await side
    .getByRole("textbox", { name: "Value", exact: true })
    .fill("Shipped {{state.shipped}}");
  await expect(canvas.locator("#statistic1")).toContainText("Shipped 0");
  await page.getByRole("button", { name: "Try It" }).click();
  await canvas.locator("#ordersTable tbody tr").first().click();
  await canvas.locator("#button1 button").click();
  await expect(canvas.locator("#statistic1")).toContainText("Shipped 1031", {
    timeout: 60000,
  });
  await page.getByRole("button", { name: "Edit", exact: true }).click();

  // Moving and sizing with the pointer and with the keyboard, and Undo.
  await canvas.locator("#ordersTable").click();
  const before = await at("ordersTable");
  const corner = await canvas
    .locator("#ordersTable > .wv-corner")
    .boundingBox();
  await drag(middle(corner), {
    x: corner.x - before.width * 0.25,
    y: corner.y - 60,
  });
  await expect
    .poll(async () => (await at("ordersTable")).width)
    .toBeLessThan(before.width - 20);
  await expect
    .poll(async () => (await at("ordersTable")).height)
    .toBeLessThan(before.height - 20);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect
    .poll(async () => Math.round((await at("ordersTable")).width))
    .toBe(Math.round(before.width));
  await page.getByRole("button", { name: "Redo" }).click();
  await expect
    .poll(async () => (await at("ordersTable")).width)
    .toBeLessThan(before.width - 20);
  await side.getByRole("tab", { name: "Settings" }).click();
  const row = side.getByLabel("Row", { exact: true });
  const top = Number(await row.inputValue());
  await canvas.locator("#ordersTable").press("ArrowDown");
  await expect(row).toHaveValue(String(top + 1));

  // One component's style, and CSS for the whole app.
  await canvas.locator("#card1").click({ position: { x: 5, y: 5 } });
  await side.getByRole("tab", { name: "Style" }).click();
  await side
    .getByLabel("Background", { exact: true })
    .fill("rgb(250, 240, 200)");
  await expect(canvas.locator("#card1 > .wv-body")).toHaveCSS(
    "background-color",
    "rgb(250, 240, 200)",
  );
  await side
    .getByLabel("CSS for This Component")
    .fill("& { outline: 3px solid rgb(1, 2, 3); }");
  await expect(canvas.locator("#card1")).toHaveCSS("outline-width", /3px|2px/);
  await page.getByRole("button", { name: "Styles", exact: true }).click();
  const css = page.locator(".va-css .monaco-editor");
  await css.locator(".view-lines").click({ timeout: 20000 });
  await page.keyboard.press("Control+End");
  await page.keyboard.insertText("#text1 .wv-text { color: rgb(9, 99, 9); }");
  await expect(canvas.locator("#text1 .wv-text")).toHaveCSS(
    "color",
    "rgb(9, 99, 9)",
  );
  await shot(page, "styles");

  // A React component of one's own, imported from a file.
  await page.getByRole("button", { name: "Components", exact: true }).click();
  await page.getByRole("button", { name: "New Component" }).click();
  const component = page.locator("dialog", { hasText: "New Component" });
  await component.getByLabel("Import a React component").setInputFiles({
    name: "rating-stars.tsx",
    mimeType: "text/plain",
    buffer: Buffer.from(`import { useState } from "react";
export const inputs = { label: "text" };
export const outputs = ["stars"];
export const events = ["rate"];
export default function RatingStars({ label, set, emit }: { label?: string; set: (o: string, v: unknown) => void; emit: (e: string) => void }) {
  const [n, setN] = useState(0);
  return <button onClick={() => { setN(n + 1); set("stars", n + 1); emit("rate"); }}>{label ?? "Rate"}: {n}</button>;
}
`),
  });
  await expect(component.getByLabel("Component name")).toHaveValue(
    "RatingStars",
  );
  await component.getByRole("button", { name: "Import Component" }).click();
  await page.getByRole("button", { name: "Update the Page" }).click();
  await expect(page.getByText("On the page as RatingStars.")).toBeVisible({
    timeout: 60000,
  });
  await shot(page, "components");
  await page.getByRole("button", { name: "Build", exact: true }).click();
  await expect(canvas.locator("#ordersTable")).toContainText("Oak and Co", {
    timeout: 60000,
  });
  await add("RatingStars");
  await side
    .getByRole("textbox", { name: "label", exact: true })
    .fill("Your rating");
  await expect(canvas.locator("#ratingStars1")).toContainText("Your rating: 0");
  await page.getByRole("button", { name: "Try It" }).click();
  await canvas.getByRole("button", { name: "Your rating: 0" }).click();
  await side.getByRole("tab", { name: "State" }).click();
  await expect(
    state.locator("summary", { hasText: "ratingStars1" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();

  // Its source is the app's files, in the Code view too.
  await page.getByRole("button", { name: "Code", exact: true }).click();
  await expect(page.getByRole("navigation", { name: "Files" })).toContainText(
    "components/RatingStars.tsx",
  );
  await expect(page.locator(".va-code .view-lines")).toContainText(
    '"version": 1',
    { timeout: 20000 },
  );

  // Saved, deployed and opened with.
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.locator(".va-page > .notice")).toContainText("App saved.");
  await page.getByRole("button", { name: "Deploy", exact: true }).click();
  await expect(page.locator(".va-page > .notice")).toContainText(
    "Deployed version",
    { timeout: 60000 },
  );
  await page
    .locator(".va-title")
    .getByRole("button", { name: "Settings" })
    .click();
  const start = page.getByRole("checkbox", {
    name: "Open this app when people open the workspace",
  });
  await start.click();
  await expect(start).toBeChecked();
  await shot(page, "settings");
  await page.getByRole("tab", { name: "Reports" }).click();
  await page.getByRole("button", { name: "New Report" }).click();
  await shot(page, "report");

  // Whoever only uses the workspace starts in the app.
  const member = await browser.newPage({
    viewport: { width: 1280, height: 900 },
  });
  member.on("pageerror", (e) => errors.push(e.message));
  await member.goto(base);
  await member.getByLabel(fieldLabel("Username")).fill("builder-member");
  await member
    .getByLabel(fieldLabel("Password"))
    .fill("builder-member-password-2026");
  await member.getByRole("button", { name: "Sign In", exact: true }).click();
  await member
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .waitFor();
  const [invite] = await call(member, "/api/invitations", null, "GET");
  await call(member, `/api/invitations/${invite.id}/accept`);
  await member.reload();
  await openArea(member, "Automation");
  await expect(
    member.getByRole("heading", { name: "Orders", level: 1 }),
  ).toBeVisible();
  const app = member
    .frameLocator(".workspace-start iframe")
    .frameLocator("iframe.app-host-frame");
  await expect(app.locator("#text1")).toContainText(
    "Orders for builder-member",
    { timeout: 60000 },
  );
  await expect(app.locator("#ordersTable")).toContainText("Fern Studio", {
    timeout: 60000,
  });
  await app.locator("#statusFilter select").selectOption("Shipped");
  await expect(app.locator("#ordersTable")).not.toContainText("Fern Studio", {
    timeout: 60000,
  });
  await shot(member, "member");
  // On a phone the components follow each other.
  await member.setViewportSize({ width: 390, height: 844 });
  await member.goto(base + "/apps/orders");
  const phone = member.frameLocator("iframe.app-host-frame");
  await expect(phone.locator("#ordersTable")).toContainText("Fern Studio", {
    timeout: 60000,
  });
  await shot(member, "phone");
  assert.deepEqual(errors, []);
  console.log("app-builder: ok");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page
      .screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT, fullPage: true })
      .catch(() => {});
  console.error(errors, problems.slice(-8));
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
