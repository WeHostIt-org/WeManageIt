import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Boxes that suggest values outside Work: the list is chosen from by pointer
// and keyboard, a box inside a menu keeps the menu open, and a box still
// takes any text. Use a fresh workspace: set WMI_BASE_URL and
// WMI_SETUP_TOKEN. WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS
// names a folder for screenshots.
const expect = baseExpect.configure({ timeout: 10000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
const shots = process.env.WMI_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1280, height: 900 },
  colorScheme: "dark",
});
const page = await context.newPage();
page.setDefaultTimeout(10000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  shots && page.screenshot({ path: path.join(shots, name + ".png") });

async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  const text = await r.text();
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${text}`);
  return text ? JSON.parse(text) : null;
}
const list = page.getByRole("listbox", { name: "Suggestions" });
try {
  const login = {
    username: "suggest-admin",
    password: crypto.randomBytes(18).toString("base64url"),
  };
  await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);

  const action = await request("/actions", "POST", {
    name: "greet",
    script: "export function main() { return 1; }\n",
  });
  await request(`/actions/${action.id}/run`, "POST", {
    version: 1,
    arguments: {},
  });

  // A time zone is found by a part of its name, and chosen by keyboard.
  await page.goto(base + "/#settings/general");
  const zone = page.getByLabel("Time Zone").first();
  await zone.fill("amsterd");
  await expect(list.getByRole("option")).toHaveCount(1);
  await shot("suggest-zone");
  await zone.press("ArrowDown");
  await zone.press("Enter");
  await expect(zone).toHaveValue("Europe/Amsterdam");
  await expect(list).toHaveCount(0);

  // In a menu, choosing from the list leaves the menu open, and Escape
  // closes only the list. A kind that is not suggested is taken too.
  await page.goto(base + "/#Executions");
  await page.getByRole("button", { name: "Discard Changes" }).click();
  await page.getByRole("button", { name: "All filters" }).click();
  const kind = page.getByLabel("Kind", { exact: true });
  await kind.fill("made.up");
  await expect(list).toHaveCount(0);
  await expect(kind).toHaveValue("made.up");
  await kind.fill("");
  const first = list.getByRole("option").first();
  const name = await first.innerText();
  await shot("suggest-kind");
  await first.click();
  await expect(kind).toHaveValue(name);
  await expect(list).toHaveCount(0);
  await kind.press("ArrowDown");
  await expect(list).toBeVisible();
  await kind.press("Escape");
  await expect(list).toHaveCount(0);
  await expect(kind).toBeVisible();

  // The audit log's person, by pointer.
  await page.goto(base + "/#Activity");
  const person = page.getByLabel("Person", { exact: true });
  await person.click();
  await list.getByRole("option", { name: login.username }).click();
  await expect(person).toHaveValue(login.username);
  await shot("suggest-audit");
  assert.deepEqual(errors, [], "page errors");
  console.log("suggestions: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "suggest-failed.png") });
  throw e;
} finally {
  await browser.close();
}
