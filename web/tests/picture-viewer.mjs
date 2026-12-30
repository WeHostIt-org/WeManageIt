import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A click on a picture enlarges it in a popup in the middle of the screen:
// a file on a Work issue and a picture in a dashboard's text, for real. Set
// WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token) throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE || undefined,
});
const page = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
  reducedMotion: "reduce",
});
page.setDefaultTimeout(10000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (name) => {
  if (shots) await page.screenshot({ path: `${shots}/picture-${name}.png` });
};
const field = (label) => page.getByLabel(fieldLabel(label));
async function request(route, data, type) {
  const r = await page.request.fetch(base + "/api" + route, {
    method: data === undefined ? "GET" : "POST",
    data,
    headers: { "X-WMI-Request": "1", ...(type && { "Content-Type": type }) },
  });
  assert.ok(r.ok(), `${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}

/** enlarged checks the popup that open's click makes, and closes it. */
async function enlarged(open, name) {
  const small = await open.locator("img").or(open).last().boundingBox();
  await open.click();
  const popup = page.getByRole("dialog", { name, exact: true });
  await expect(popup).toBeVisible();
  const box = await popup.boundingBox();
  const { width, height } = page.viewportSize();
  assert.ok(
    Math.abs(box.x * 2 + box.width - width) < 20 &&
      Math.abs(box.y * 2 + box.height - height) < 3,
    `the popup is not in the middle: ${JSON.stringify(box)}`,
  );
  const picture = popup.locator("img");
  await expect
    .poll(async () => (await picture.boundingBox()).width)
    .toBeGreaterThan(small.width * 1.3);
  return popup;
}

try {
  await page.goto(base);
  await field("Setup token").fill(token);
  await field("Username").fill("picture-admin");
  await field("Password").fill("picture-viewer-password-2026");
  await createWorkspace(page);
  const png = await page.screenshot();

  await request("/work/projects", {
    key: "PIC",
    name: "Pictures",
    template: "scrum",
  });
  const type = (await request("/work/issue-types")).find(
    (t) => t.name === "Task",
  );
  const issue = await request("/work/issues", {
    projectId: "PIC",
    typeId: type.id,
    summary: "A page looks wrong",
  });
  const file = await request(
    `/work/issues/${issue.key ?? "PIC-1"}/attachments?name=screen.png`,
    png,
    "image/png",
  );
  await page.goto(`${base}/#work/PIC-1`);
  const thumb = page.getByRole("button", { name: /screen\.png/ }).first();
  await expect(thumb.locator("img")).toBeVisible();
  let popup = await enlarged(thumb, "screen.png");
  await expect(popup.getByRole("link", { name: "Download" })).toBeVisible();
  await shot("issue");
  // A click beside the picture's popup closes it.
  await page.mouse.click(5, 5);
  await expect(popup).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await thumb.click();
  await expect(popup.getByRole("button", { name: "Close" })).toBeInViewport();
  await shot("phone");
  await page.keyboard.press("Escape");
  await expect(popup).toHaveCount(0);
  await expect(page.getByText("A page looks wrong").first()).toBeVisible();
  await page.setViewportSize({ width: 1440, height: 1000 });
  console.log("ok  a file on an issue");

  const src = `/api/work/attachments/${file.id}?inline=true`;
  await request("/dashboards", {
    name: "Pictures",
    layouts: { lg: [{ i: "a", x: 0, y: 0, w: 4, h: 8 }] },
    widgets: [
      {
        id: "a",
        type: "obs.text",
        title: "Rack",
        config: {
          options: {
            mode: "html",
            content: `<img src="${src}" alt="The rack" width="200"> <a href="#Cloud"><img src="${src}" alt="Cloud" width="100"></a>`,
          },
        },
      },
    ],
  });
  await page.goto(`${base}/#dashboard/pictures`);
  const rack = page.getByRole("button", { name: "Enlarge: The rack" });
  await expect(rack).toBeVisible();
  popup = await enlarged(rack, "The rack");
  await shot("dashboard");
  await popup.getByRole("button", { name: "Close" }).click();
  await expect(popup).toHaveCount(0);
  await rack.focus();
  await page.keyboard.press("Enter");
  await expect(popup).toBeVisible();
  await page.keyboard.press("Escape");
  // A picture that is a link stays one.
  await page.getByRole("img", { name: "Cloud" }).click();
  await page.waitForURL(/#Cloud/);
  console.log("ok  a picture in a dashboard's text");

  assert.deepEqual(errors, []);
  console.log("Picture viewer passed");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
}
