// Every section of Work Settings says what its settings apply to, in the
// built app with Core's API mocked.
//
//   node tests/work-settings-scope.mjs [dist]
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const app = await mockApp({
  "/work/settings": {
    createRole: "operator",
    maxAttachmentMb: 10,
    attachmentTypes: ["png", "txt"],
    maxLevel: 1,
    absenceVisibility: "team",
    importKeepDays: 30,
    hoursPerDay: 8,
    daysPerWeek: 5,
    aiInternalComments: false,
    panelPlugins: [],
    pluginGrants: {},
    version: 1,
    canAdminister: true,
  },
  "/work/choices": {
    priorities: [{ id: "high", name: "High", archived: false, builtIn: true }],
    resolutions: [{ id: "done", name: "Done", archived: false, builtIn: true }],
    version: 1,
  },
  "/work/projects": [],
  "/work/issue-types": [],
  "/work/statuses": [],
  "/work/link-types": [],
  "/work/fields": [],
  "/work/screens": { kind: "create", fields: [] },
  "/work/workflows": [],
  "/work/schemes": [],
  "/work/calendars": [],
  "/work/orgs": [],
  "/work/customers": [],
  "/work/canned": [],
  "/work/imports": [],
  "/flows/work-rules": [],
});
const everyProject = "This Workspace, in every Work project";
const desks = "This Workspace, in every service desk";
const marks = {
  general: [everyProject],
  types: [everyProject],
  statuses: [everyProject],
  choices: [everyProject],
  links: [everyProject],
  fields: ["This Workspace, in the projects each field names, or in all"],
  screens: [everyProject],
  workflows: [everyProject],
  schemes: ["This Workspace, in the projects a scheme is applied to"],
  automation: ["This Workspace, in the projects each rule names, or in all"],
  calendars: [desks],
  customers: [desks],
  canned: ["Your Account, and the desks you share a response with"],
  imports: [
    "This Workspace, in the project each import names",
    "This Workspace, in the projects the file names",
  ],
};
for (const width of [1440, 390]) {
  for (const [section, expected] of Object.entries(marks)) {
    const page = await app.open("#Work%20settings?section=" + section, {
      width,
    });
    const labels = page.locator("main .setting-scope-label");
    await labels.first().waitFor();
    assert.deepEqual(
      await labels.allInnerTexts(),
      expected.map((e) => "Applies to: " + e),
      section,
    );
    assert.equal(
      await page.getByText("Unsaved changes").count(),
      0,
      section + " opens without changes",
    );
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
      `${section} scrolls sideways at ${width} px`,
    );
    await app.shoot(page, `work-${section}-${width}`);
    await page.context().close();
  }
  // The sections are the ones the page lists.
  if (width === 1440) {
    const page = await app.open("#Work%20settings");
    const nav = page.getByRole("navigation", { name: "Work Settings" });
    assert.equal(
      await nav.getByRole("link").count(),
      Object.keys(marks).length,
      "a section of Work Settings is missing from this test",
    );
    await page.context().close();
  }
}
await app.close();
console.log("Work Settings: every section says what it applies to");
