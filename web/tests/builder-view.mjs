import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { fieldLabel, createWorkspace } from "./support.mjs";

// The Flow Builder's view against the real server: Ctrl-drag selects an
// area and Ctrl-click still adds one node, the canvas says so until it has
// been done, the node panel's categories fold and stay folded, and full
// screen covers the window with dialogs above it. WMI_SCREENSHOTS saves
// screenshots into that directory.
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core");
const shots = process.env.WMI_SCREENSHOTS;
const mod = process.platform === "darwin" ? "Meta" : "Control";
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = async (name) => {
  if (shots)
    await page.screenshot({ path: `${shots}/builder-view-${name}.png` });
};
const node = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const selected = page.locator(".react-flow__node.selected");
const palette = page.getByRole("complementary", { name: "Add a node" });

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("view-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-builder-view-2026");
  await createWorkspace(page);
  const made = await page.request.post(base + "/api/flows", {
    headers: { "X-WMI-Request": "1" },
    data: {
      name: "wide",
      kind: "graph",
      graph: {
        nodes: ["start", "a", "b", "c"].map((id, i) => ({
          id,
          name: id === "start" ? "Start" : `Step ${id.toUpperCase()}`,
          type: id === "start" ? "trigger.manual" : "core.noop",
          position: [i * 280, 0],
          settings: {},
        })),
        edges: [
          { id: "e1", source: "start", target: "a" },
          { id: "e2", source: "a", target: "b" },
          { id: "e3", source: "b", target: "c" },
        ],
        settings: {},
      },
    },
  });
  assert.ok(made.ok(), await made.text());
  await page.goto(base + "/#Flows");
  await page.getByRole("button", { name: /^wide/ }).click();
  await expect(node("c")).toBeVisible();

  // Ctrl-drag around two nodes.
  const hint = page.locator(".bn-hint");
  await expect(hint).toBeVisible();
  await page.locator(".bn-controls").scrollIntoViewIfNeeded();
  await shot("hint");
  const a = await node("a").boundingBox();
  const b = await node("b").boundingBox();
  await page.keyboard.down(mod);
  await page.mouse.move(a.x - 12, a.y - 24);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width + 12, b.y + b.height + 24, { steps: 8 });
  await page.mouse.up();
  await expect(selected).toHaveCount(2);
  await expect(hint).toHaveCount(0);
  // Ctrl-click adds one, and takes one out.
  await node("c").click();
  await expect(selected).toHaveCount(3);
  await node("a").click();
  await expect(selected).toHaveCount(2);
  await page.keyboard.up(mod);
  await shot("selected");
  console.log("ok  Ctrl-drag selects an area, and Ctrl-click one node");

  // A plain drag still moves the canvas.
  const before = await node("a").boundingBox();
  await page.mouse.move(a.x, a.y - 120);
  await page.mouse.down();
  await page.mouse.move(a.x + 60, a.y - 80, { steps: 4 });
  await page.mouse.up();
  const after = await node("a").boundingBox();
  assert.ok(Math.abs(after.x - before.x - 60) < 8, "the canvas did not move");

  // Categories fold, stay folded after a reload, and a search opens them.
  if (!(await palette.isVisible()))
    await page.getByRole("button", { name: "Add Node" }).first().click();
  const category = palette.getByRole("button", { name: /^Triggers/ });
  const inside = palette.getByRole("button", { name: /^Manual|^Schedule/ });
  await expect(inside.first()).toBeVisible();
  await category.click();
  await expect(category).toHaveAttribute("aria-expanded", "false");
  await expect(inside).toHaveCount(0);
  await shot("folded");
  await page.reload();
  await page.getByRole("button", { name: /^wide/ }).click();
  await expect(node("c")).toBeVisible();
  await expect(hint).toHaveCount(0);
  if (!(await palette.isVisible()))
    await page.getByRole("button", { name: "Add Node" }).first().click();
  await expect(category).toHaveAttribute("aria-expanded", "false");
  await palette.getByLabel("Search nodes").fill("schedule");
  await expect(inside.first()).toBeVisible();
  await palette.getByLabel("Search nodes").fill("");
  await expect(inside).toHaveCount(0);
  await category.click();
  await expect(inside.first()).toBeVisible();
  console.log("ok  categories fold and stay as they were left");

  // Escape in the search closes the palette over the canvas.
  await palette.getByLabel("Search nodes").press("Escape");

  // Full screen covers the window; dialogs open over it; Save is there.
  await page.getByRole("button", { name: "Full Screen", exact: true }).click();
  const editor = page.locator(".bn-editor");
  const exit = page.getByRole("button", { name: "Exit Full Screen" });
  await expect(exit).toBeVisible();
  await page.waitForFunction(() => {
    const r = document.querySelector(".bn-editor").getBoundingClientRect();
    return (
      r.x === 0 &&
      r.y === 0 &&
      r.width === innerWidth &&
      r.height === innerHeight
    );
  });
  const on = await editor.evaluate((el) =>
    [
      [8, 8],
      [innerWidth - 8, innerHeight - 8],
      [innerWidth / 2, 8],
      [8, innerHeight / 2],
    ].every(([x, y]) => el.contains(document.elementFromPoint(x, y))),
  );
  assert.ok(on, "something of the page shows over the editor");
  await shot("full-screen");
  await page.locator(".bn-canvas").focus();
  await page.keyboard.press("?");
  const help = page.locator("dialog", { hasText: "Keyboard Shortcuts" });
  await expect(help).toBeVisible();
  await shot("full-screen-dialog");
  await page.getByRole("button", { name: "Close dialog" }).click();
  await node("a").click();
  await page
    .getByRole("complementary", { name: /^Node / })
    .getByLabel("Name", { exact: true })
    .fill("Renamed");
  await editor.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    editor.getByRole("button", { name: "Save", exact: true }),
  ).toBeDisabled();
  await exit.click();
  await expect(exit).toHaveCount(0);
  assert.equal(await page.evaluate(() => !!document.fullscreenElement), false);
  // F does the same from the canvas.
  await page.locator(".bn-canvas").focus();
  await page.keyboard.press("f");
  await expect(exit).toBeVisible();
  await page.locator(".bn-canvas").focus();
  await page.keyboard.press("f");
  await expect(exit).toHaveCount(0);
  console.log("ok  full screen covers the window, with dialogs above it");
  assert.deepEqual(errors, []);
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
