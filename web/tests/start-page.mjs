// The Start page in a real browser, no Core needed (see harness.mjs): tiles
// with their states, the editor with the keyboard, widgets, wall links, the
// wall view, a tenant's links and the phone layout.
//
//   node tests/start-page.mjs
import assert from "node:assert/strict";
import { src, start } from "./harness.mjs";

const t = await start({
  name: "start-page",
  imports: `import StartPage from ${src("modules/start/StartPage")};
import Wall from ${src("modules/start/Wall")};
import TenantStart from ${src("modules/start/TenantStart")};`,
  pages: `{
  start: () => <StartPage admin />,
  reader: () => <StartPage admin={false} />,
  wall: () => <Wall token="wms_example" />,
  tenant: () => <TenantStart canEdit />,
}`,
});

const at = "2026-12-20T09:30:00Z";
const tile = (id, title, url, icon, note = "") => ({
  id,
  title,
  url,
  icon,
  note,
  monitorId: "",
});
const definition = {
  density: "comfortable",
  auto: true,
  groups: [
    {
      name: "Office",
      tiles: [
        tile("a", "Wiki", "https://wiki.example.com", "book", "How we work"),
        tile("b", "Mail", "https://mail.example.com", "message"),
        tile("c", "Photos", "https://photos.example.com", "image"),
      ],
    },
    {
      name: "Operations",
      tiles: [
        tile("d", "Git", "https://git.example.com", "git"),
        tile("e", "Monitors", "#Monitors", "check", "In WeManageIt"),
        tile("f", "Broken", "javascript:alert(1)", ""),
      ],
    },
  ],
  widgets: [
    { kind: "announcement", title: "", text: "Backups move on Friday." },
    { kind: "services", title: "", text: "" },
    { kind: "alerts", title: "", text: "" },
  ],
};
const page = {
  id: "p1",
  name: "Team",
  shared: true,
  everyone: true,
  users: [],
  groups: [],
  position: 0,
  version: 3,
  canEdit: true,
  updatedBy: "alex",
  updatedAt: at,
  definition,
};
const status = (state, latencyMs = null) => ({ state, latencyMs, since: at });
const live = {
  version: 3,
  statuses: {
    a: status("up", 42),
    b: status("down"),
    c: status("degraded", 900),
    d: status("maintenance"),
  },
  auto: [
    tile("app-1", "Paperless-ngx", "https://documents.example.com", "file"),
  ],
  widgets: [
    {
      kind: "announcement",
      title: "",
      state: "ok",
      tone: "neutral",
      summary: "Backups move on Friday.",
      items: [],
    },
    {
      kind: "services",
      title: "",
      state: "ok",
      tone: "bad",
      summary: "11 up, 1 down",
      items: [{ label: "Mail", detail: "Down", tone: "bad", at }],
    },
    {
      kind: "alerts",
      title: "",
      state: "ok",
      tone: "good",
      summary: "No open alerts",
      items: [],
    },
  ],
  at,
};
for (const w of live.widgets) Object.assign(w, { servers: [], events: [] });
const summary = (p) => ({
  id: p.id,
  name: p.name,
  shared: p.shared,
  canEdit: p.canEdit,
  tiles: 6,
  version: p.version,
});
const answers = {
  "/start": {
    pages: [summary(page), { ...summary(page), id: "p2", name: "Mine" }],
    ownPages: true,
  },
  "/start/pages/p1": (body) => (body ? { ...page, ...body, version: 4 } : page),
  "/start/pages/p1/live": live,
  "/start/pages/p2": {
    ...page,
    id: "p2",
    name: "Mine",
    shared: false,
    definition: { ...definition, groups: [], widgets: [], auto: false },
  },
  "/start/pages/p2/live": { ...live, statuses: {}, auto: [], widgets: [] },
  "/start/discover": [
    {
      title: "Paperless-ngx",
      url: "https://documents.example.com",
      icon: "file",
      kind: "app",
      where: "apps-01",
      monitorId: "",
    },
    {
      title: "Metrics",
      url: "https://metrics.example.com",
      icon: "",
      kind: "container",
      where: "apps-01",
      monitorId: "",
    },
    {
      title: "Wiki",
      url: "https://wiki.example.com/",
      icon: "",
      kind: "monitor",
      where: "",
      monitorId: "m1",
    },
  ],
  "/uptime/monitors": [{ id: "m1", name: "Wiki" }],
  "/start/look": {
    reachable: true,
    title: "Chat",
    icon: "",
    error: "",
  },
  "/start/pages/p1/links": (body, method) =>
    method === "POST"
      ? {
          id: "l2",
          ...body,
          url: "https://core.example.com/#/shared/start/wms_example",
          createdBy: "alex",
          createdAt: at,
          expiresAt: "2027-01-19T09:30:00Z",
          seenAt: null,
        }
      : [
          {
            id: "l1",
            name: "Office wall",
            addresses: false,
            createdBy: "alex",
            createdAt: at,
            expiresAt: "2027-01-19T09:30:00Z",
            seenAt: at,
          },
        ],
  "/start/pages/p1/check": [
    {
      tileId: "a",
      title: "Wiki",
      url: "https://wiki.example.com",
      state: "ok",
      detail: "Answered 200",
    },
    {
      tileId: "b",
      title: "Mail",
      url: "https://mail.example.com",
      state: "failed",
      detail: "No answer: timeout",
    },
  ],
  "/start/settings": { landing: "overview", ownPages: true },
  "/start-links/wms_example": {
    name: "Team",
    version: 3,
    expiresAt: "2027-01-19T09:30:00Z",
    definition: {
      ...definition,
      groups: definition.groups.map((g) => ({
        ...g,
        tiles: g.tiles.map((x) => ({ ...x, url: "" })),
      })),
    },
  },
  "/start-links/wms_example/live": live,
  "/tenant/start": {
    version: 1,
    definition: {
      ...definition,
      auto: false,
      widgets: [definition.widgets[0]],
    },
  },
};

await t.check("tiles open safely and say their state in words", async () => {
  const p = await t.open("start", answers);
  const wiki = p.getByRole("link", { name: /Wiki/ });
  await wiki.getByText("Up", { exact: true }).waitFor();
  assert.equal(await wiki.getAttribute("rel"), "noopener noreferrer");
  assert.equal(await wiki.getAttribute("target"), "_blank");
  assert.match(await wiki.textContent(), /opens in a new tab/);
  assert.equal(
    await p.getByRole("link", { name: /Monitors/ }).getAttribute("target"),
    null,
  );
  assert.equal(await p.getByRole("link", { name: /Broken/ }).count(), 0);
  assert.equal(await p.locator('[href^="javascript"]').count(), 0);
  await p.getByRole("link", { name: /Mail/ }).getByText("Down").waitFor();
  await p.getByText("Paperless-ngx").waitFor();
  await t.shot(p, "start-page", { fullPage: true });
  await p.getByLabel("Search this page").fill("how we");
  assert.equal(await p.locator(".start-tile").count(), 1);
  await p.close();
});

await t.check("the editor moves tiles without a mouse and saves", async () => {
  const p = await t.open("start", answers);
  await p.getByRole("button", { name: "Edit Page" }).click();
  await p.getByRole("button", { name: "Actions for Wiki" }).focus();
  await p.keyboard.press("Enter");
  await t.shot(p, "start-page-edit");
  await p.getByRole("menuitem", { name: "Move Later" }).click();
  await p.getByText("Wiki is now number 2 in Office").waitFor();
  await p.getByRole("button", { name: "Find Apps" }).first().click();
  const found = p.getByRole("dialog");
  await found.getByText("Metrics", { exact: true }).waitFor();
  assert.equal(
    await found.getByText("Wiki").count(),
    0,
    "what is on the page is not offered",
  );
  await found.getByRole("checkbox", { name: /Metrics/ }).check();
  await t.shot(p, "start-page-find");
  await found.getByRole("button", { name: "Add 1 Tile" }).click();
  await p.getByRole("button", { name: "Add Link" }).first().click();
  const add = p.getByRole("dialog");
  await add.getByLabel("Address").fill("javascript:alert(1)");
  await add.getByLabel("Title").fill("Bad");
  await add.getByRole("button", { name: "Add Link" }).click();
  await add.getByText(/starts with http/).waitFor();
  await add.getByLabel("Address").fill("https://chat.example.com");
  await add.getByLabel("Title").fill("Chat");
  await t.shot(p, "start-page-tile");
  await add.getByRole("button", { name: "Add Link" }).click();
  await p.getByRole("button", { name: "Save", exact: true }).click();
  await p.getByText("Saved Team.").waitFor();
  const put = p.sent.find((s) => s.to === "PUT /start/pages/p1");
  assert.deepEqual(
    put.body.definition.groups[0].tiles.map((x) => x.title),
    ["Mail", "Wiki", "Photos", "Metrics", "Chat"],
  );
  assert.equal(put.body.version, 3);
  await p.close();
});

await t.check("wall links are shown once, and links are checked", async () => {
  const p = await t.open("start", answers);
  const more = async (item) => {
    await p.locator(".start-bar").getByRole("button", { name: /More/ }).click();
    await p.getByRole("menuitem", { name: item }).click();
    return p.getByRole("dialog");
  };
  let d = await more("Wall Links");
  await d.getByText("Office wall").waitFor();
  await d.getByLabel("Screen").fill("Lobby");
  await d.getByRole("button", { name: "Make Link" }).click();
  await d.getByText("It is not shown again").waitFor();
  await t.shot(p, "start-page-wall-links");
  assert.equal(p.sent[0].body.addresses, false);
  await d.getByRole("button", { name: /Close/ }).first().click();
  d = await more("Check Links");
  await d.getByText("1 address does not answer.").waitFor();
  await d.getByRole("button", { name: /Close/ }).first().click();
  await more("Page Settings");
  await t.shot(p, "start-page-settings");
  await p.close();
});

await t.check(
  "widgets draw the month, the servers' load and what is new",
  async () => {
    const meters = (cpu, memory, disk) => [
      { label: "Processor", value: cpu, warning: 80, critical: 95 },
      { label: "Memory", value: memory, warning: 85, critical: 95 },
      { label: "Disk", value: disk, warning: 80, critical: 90 },
    ];
    const widget = (kind, summary, extra) => ({
      kind,
      title: "",
      state: "ok",
      tone: "neutral",
      summary,
      items: [],
      servers: [],
      events: [],
      ...extra,
    });
    const event = (label, from, to = from, freeze = false) => ({
      label,
      from,
      to,
      freeze,
    });
    const p = await t.open("start", {
      ...answers,
      "/start/pages/p1/live": {
        ...live,
        widgets: [
          widget("gauges", "1 server is above the warning level", {
            tone: "bad",
            servers: [
              { name: "backup-01", meters: meters(12, 48, 93) },
              { name: "apps-01", meters: meters(41, 72, 60) },
            ],
          }),
          widget("calendar", "3 changes planned", {
            events: [
              event("Patch apps-01", "2026-12-08T14:00:00Z"),
              event("Update apps", "2026-12-22T14:00:00Z"),
              event(
                "Year-end freeze",
                "2026-12-24T12:00:00Z",
                "2026-12-29T12:00:00Z",
                true,
              ),
              event("Move the database", "2026-12-30T14:00:00Z"),
            ],
          }),
          widget("news", "You run version 1.34.0", {
            items: [
              {
                label: "Your Own Date and Time",
                detail: "Settings",
                tone: "neutral",
                at: null,
              },
            ],
          }),
        ],
      },
    });
    await p.getByRole("meter", { name: "Disk of backup-01" }).waitFor();
    const month = p.getByRole("table", { name: "December 2026" });
    await month.getByText(/today/).waitFor({ state: "attached" });
    assert.equal(await month.getByText(/change freeze/).count(), 6);
    assert.equal(await month.getByText(/1 planned/).count(), 3);
    await p.getByText("Move the database").waitFor();
    assert.equal(await p.getByText("Patch apps-01").count(), 0);
    await p.getByText("Your Own Date and Time").waitFor();
    await t.shot(p, "start-page-widgets", { fullPage: true });
    await p.close();
  },
);

await t.check("a reader gets no administrator actions", async () => {
  const p = await t.open("reader", {
    ...answers,
    "/start": {
      pages: [summary({ ...page, canEdit: false })],
      ownPages: false,
    },
    "/start/pages/p1": { ...page, canEdit: false },
  });
  await p.getByRole("link", { name: /Wiki/ }).waitFor();
  assert.equal(await p.getByRole("button", { name: "Edit Page" }).count(), 0);
  assert.equal(await p.getByRole("button", { name: "New Page" }).count(), 0);
  await p.close();
});

await t.check("the wall reads by itself and stops when it ends", async () => {
  let reads = 0,
    ended = false;
  const p = await t.open(
    "wall",
    {
      ...answers,
      "/start-links/wms_example/live": () => {
        reads++;
        return ended
          ? undefined
          : { ...live, auto: live.auto.map((x) => ({ ...x, url: "" })) };
      },
    },
    { width: 1600, height: 900 },
  );
  await p.getByText("Wiki").waitFor();
  assert.equal(await p.locator("a.start-tile").count(), 0);
  await t.shot(p, "start-page-wall");
  await p.waitForTimeout(5600);
  assert.ok(reads >= 2, "read again within five seconds");
  ended = true;
  await p.locator(".start-tile").first().waitFor({ state: "detached" });
  await p.close();
});

await t.check("a tenant's Admin keeps its links", async () => {
  const p = await t.open("tenant", answers);
  await p.getByText("Backups move on Friday.").waitFor();
  await t.shot(p, "start-page-tenant");
  await p.getByRole("button", { name: "Edit Links" }).click();
  assert.equal(await p.getByRole("button", { name: "Find Apps" }).count(), 0);
  await p.getByLabel("Announcement").fill("Closed on Monday.");
  await p.getByRole("button", { name: "Save", exact: true }).click();
  await p.getByRole("button", { name: "Edit Links" }).waitFor();
  assert.equal(p.sent[0].body.definition.widgets[0].text, "Closed on Monday.");
  await p.close();
});

await t.check("nothing scrolls sideways on a phone", async () => {
  const p = await t.open("start", answers, { width: 390, height: 844 });
  await p.getByRole("link", { name: /Wiki/ }).waitFor();
  await t.shot(p, "start-page-phone");
  const wide = () =>
    p.evaluate(() => document.documentElement.scrollWidth - innerWidth);
  assert.ok((await wide()) <= 0, "the page");
  await p.getByRole("button", { name: "Edit Page" }).click();
  assert.ok((await wide()) <= 0, "the editor");
  await p.close();
});

await t.finish();
