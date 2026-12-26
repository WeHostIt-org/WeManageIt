// Stars of single items and the address of the open Compose Stack, in the
// built app with Core's API mocked: each list and page has the star, a row's
// and its page's star are one favourite, and the sidebar opens the list.
//
//   node tests/item-stars.mjs [dist]
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const PAGE = "#Compose%20stacks";
const favourites = [];
const list = () => ({ items: [...favourites], limit: 100, recent: 5 });
const container = {
  Id: "0123456789abcdef",
  Names: ["/shop-web-1"],
  Image: "nginx:1.29",
  State: "running",
  Status: "Up 2 hours",
  Ports: [],
  Labels: {},
  Created: 1765000000,
};
const app = await mockApp({
  "/me/quick-access": list,
  "/me/quick-access/items": ({ body }) => {
    favourites.push({
      ...body,
      id: "q" + (favourites.length + 1),
      position: favourites.length,
      createdAt: "2026-12-25T10:00:00Z",
    });
    return list();
  },
  "DELETE /me/quick-access/items/q1": () => {
    favourites.splice(
      favourites.findIndex((e) => e.id === "q1"),
      1,
    );
    return list();
  },
  "/stacks": [
    {
      id: "k1",
      name: "shop",
      environmentId: "e1",
      version: 1,
      definition: "services:\n  web:\n    image: nginx\n",
      updated: "2026-01-01T00:00:00Z",
      services: [{ name: "web", image: "nginx" }],
      configuration: {
        source: "editor",
        files: [],
        hostFiles: [],
        envFile: "",
        bindings: {},
        arguments: {},
        ignoredServices: [],
      },
    },
  ],
  "/stacks/status": [],
  "/stacks/k1/services": { services: [], health: "unknown" },
  "/image-updates": { images: [], policies: [] },
  "/compliance/drift": [],
  "/git/repositories": [],
  "/stack-values": [],
  "/environments/e1/containers": [container],
  "/environments/e1/containers/page": {
    items: [container],
    total: 1,
    states: { running: 1 },
  },
});
const star = (scope, name, does = "Add") =>
  scope.getByRole("button", {
    name:
      does === "Add"
        ? `Add ${name} to Quick Access`
        : `Remove ${name} from Quick Access`,
    exact: true,
  });
const at = (page) => page.evaluate(() => location.hash);

for (const scheme of ["light", "dark"]) {
  favourites.length = 0;
  let page = await app.open("#Environments", { scheme });
  const main = page.locator("#main-content");
  await star(main, "edge-1").click();
  await star(main, "edge-1", "Remove").waitFor();
  assert.deepEqual(favourites[0], {
    ...favourites[0],
    kind: "view",
    pageKey: "infrastructure/environments",
    href: "#server/e1/overview",
    label: "edge-1",
  });
  await app.shoot(page, `stars-environments-${scheme}`);
  // The Server's own page shows the same star, on any tab, and no second
  // star or pin for the same link.
  await page.goto("http://wmi.test/#server/e1/overview");
  await star(main, "edge-1", "Remove").waitFor();
  assert.equal(await page.locator(".page-star:visible").count(), 1);
  await app.shoot(page, `stars-server-${scheme}`);
  await star(main, "edge-1", "Remove").click();
  await star(main, "edge-1").waitFor();
  assert.equal(favourites.length, 0);

  await page.goto("http://wmi.test/#Containers");
  await star(main, "shop-web-1").click();
  await star(main, "shop-web-1", "Remove").waitFor();
  assert.equal(favourites[0].href, "#container/e1/shop-web-1/overview");
  await app.shoot(page, `stars-containers-${scheme}`);

  // The sidebar's own link opens the list, not the Stack left open.
  await page.goto("http://wmi.test/" + PAGE + "?stack=k1");
  const head = page.locator(".stack-editor-head");
  await star(head, "shop").waitFor();
  await app.shoot(page, `stars-stack-${scheme}`);
  await page
    .getByRole("navigation", { name: "Main navigation" })
    .getByRole("button", { name: /^Compose Stacks/ })
    .click();
  await head.waitFor({ state: "detached" });
  assert.equal(await at(page), PAGE);
  await page.goBack();
  await head.waitFor();
  assert.equal(await at(page), PAGE + "?stack=k1");
  await page.context().close();
  console.log("ok  ", scheme);
}
for (const hash of ["#Environments", "#Containers", PAGE]) {
  await app.narrow(hash);
  console.log("ok  ", hash, "at 320px");
}
await app.close();
console.log("All item star checks passed.");
