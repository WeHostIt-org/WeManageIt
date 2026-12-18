// Remote Access graphical sessions in a real browser against the built
// app (npm run build), with Core's API and the session's WebSocket mocked:
// an RDP connection opens as a desktop drawn on a canvas, input reaches the
// socket as Guacamole instructions, text from the desktop's clipboard and a
// file from the desktop wait in the Clipboard And Files panel (the file
// never downloads by itself), the Graphical Gateway dialog, the policy
// editor's graphical rights, and a 390px screen.
//
//   node tests/remote-graphical.mjs [dist]
//
// WMI_SHOTS names a folder for screenshots at 1440 and 390 px.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_SHOTS || "";
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

// A solid-colour PNG, made here so the test needs no image file.
function png(w, h, [r, g, b]) {
  const crcTable = Array.from({ length: 256 }, (_, n) => {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    return c >>> 0;
  });
  const crc = (buf) => {
    let c = 0xffffffff;
    for (const x of buf) c = crcTable[(c ^ x) & 0xff] ^ (c >>> 8);
    return (c ^ 0xffffffff) >>> 0;
  };
  const chunk = (type, data) => {
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length);
    const td = Buffer.concat([Buffer.from(type), data]);
    const c = Buffer.alloc(4);
    c.writeUInt32BE(crc(td));
    return Buffer.concat([len, td, c]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr[8] = 8;
  ihdr[9] = 2;
  const row = Buffer.concat([
    Buffer.from([0]),
    Buffer.from(Array.from({ length: w }, () => [r, g, b]).flat()),
  ]);
  const raw = Buffer.concat(Array.from({ length: h }, () => row));
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk("IHDR", ihdr),
    chunk("IDAT", zlib.deflateSync(raw)),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}
const enc = (op, ...args) =>
  [op, ...args.map(String)].map((v) => `${[...v].length}.${v}`).join(",") + ";";

const conn = (over) => ({
  id: "server:e1",
  source: "inventory",
  name: "edge-01",
  folderId: "servers",
  protocol: "ssh",
  environmentId: "e1",
  environment: "edge-01",
  port: 22,
  tags: [],
  favourite: false,
  launchable: true,
  access: "open",
  ...over,
});
const catalogue = (manage) => ({
  manage,
  folders: [
    { id: "servers", name: "Servers", automatic: true },
    { id: "f1", name: "Desktops" },
  ],
  connections: [
    conn({}),
    conn({
      id: "d1",
      source: "saved",
      name: "Office desktop",
      folderId: "f1",
      protocol: "rdp",
      host: "10.20.0.15",
      port: 3389,
      credentialName: manage ? "office-desktop" : undefined,
    }),
  ],
});
const gatewayView = {
  settings: {
    installation: "gw1",
    relayAddress: "172.17.0.1",
    sourceNetwork: "172.17.0.0/16",
    updatedBy: "pat",
  },
  gateways: [
    {
      installation: "gw1",
      name: "guacd",
      environment: "edge-01",
      address: "10.0.0.5:4822",
      status: "running",
      detail: "",
    },
    {
      installation: "gw2",
      name: "guacd-public",
      environment: "edge-02",
      address: "",
      status: "exposed",
      detail:
        "Not used: guacd has no password and listens on every address or a public one.",
    },
  ],
  ready: true,
};

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.WMI_BROWSER || undefined,
});
async function session(role, width = 1440, height = 900) {
  const calls = [];
  const sent = [];
  const context = await browser.newContext({
    viewport: { width, height },
    acceptDownloads: true,
  });
  await context.route("http://wmi.test/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    calls.push({ method: req.method(), path: p, body: req.postData() });
    const json = (body, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify(body),
      });
    const admin = role === "admin";
    if (p === "/me")
      return json({ id: "u1", username: "pat", role, displayName: "Pat" });
    if (p === "/events") return route.abort();
    if (p === "/tenancy/me") return route.fulfill({ status: 404 });
    if (p === "/auth/status") return json({ setupRequired: false });
    if (p === "/settings")
      return json({ instanceName: "WeManageIt", refreshSeconds: 60 });
    if (p === "/remote/connections") return json(catalogue(admin));
    if (p === "/remote/gateway")
      return admin
        ? json(
            req.method() === "PUT"
              ? { ...gatewayView, settings: JSON.parse(req.postData()) }
              : gatewayView,
          )
        : json({ error: "Forbidden" }, 403);
    if (p === "/terminals" && req.method() === "POST")
      return json(
        {
          id: "t1",
          name: "Office desktop",
          graphical: "rdp",
          recorded: true,
          state: "running",
        },
        201,
      );
    if (p === "/remote/policies") return json([]);
    if (p === "/remote/access-settings")
      return json({
        approvalWorkspace: "",
        requestMaxMinutes: 240,
        requestWaitHours: 24,
        breakGlassMinutes: 60,
        reviewDays: 90,
      });
    if (p === "/iam/groups") return json([]);
    if (p === "/users") return json([{ id: "u1", username: "pat" }]);
    if (
      req.method() === "GET" &&
      /^\/(environments|invitations|plugins|websites\/sites|workspaces)$/.test(
        p,
      )
    )
      return json([]);
    return route.fulfill({ status: 404, body: "{}" });
  });
  // The session's socket, as Core would serve it: Core's filter has
  // already run, so this is what a browser may see.
  await context.routeWebSocket(/\/api\/terminals\/t1\/attach$/, (ws) => {
    let started = false;
    ws.onMessage((m) => {
      const text = typeof m === "string" ? m : Buffer.from(m).toString();
      sent.push(text);
      if (started) return;
      started = true;
      const img = png(1024, 640, [32, 96, 160]).toString("base64");
      const file = Buffer.from("report line 1\n").toString("base64");
      ws.send(
        Buffer.from(
          enc("size", 0, 1024, 640) +
            enc("img", 1, 14, 0, "image/png", 0, 0) +
            enc("blob", 1, img) +
            enc("end", 1) +
            enc("clipboard", 2, "text/plain") +
            enc(
              "blob",
              2,
              Buffer.from("hello from the desktop").toString("base64"),
            ) +
            enc("end", 2) +
            enc("file", 3, "application/octet-stream", "report.txt") +
            enc("blob", 3, file) +
            enc("end", 3) +
            enc("sync", 1000),
        ),
      );
    });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const downloads = [];
  page.on("download", (d) => downloads.push(d.suggestedFilename()));
  return { context, page, calls, sent, errors, downloads };
}
async function open(page, errors, hash, heading) {
  await page.goto("http://wmi.test/" + hash);
  await page
    .getByRole("heading", { name: heading })
    .first()
    .waitFor({ timeout: 15000 })
    .catch(async (e) => {
      console.error(
        errors,
        (await page.locator("body").innerText()).slice(0, 800),
      );
      throw e;
    });
}
async function shot(page, name) {
  if (shots) await page.screenshot({ path: path.join(shots, name) });
}
async function fits(page) {
  return page.evaluate(
    () => document.documentElement.scrollWidth <= window.innerWidth + 1,
  );
}

// Someone who is not an administrator opens a desktop.
{
  const { context, page, calls, sent, errors, downloads } =
    await session("viewer");
  await open(page, errors, "#Remote%20connections", "Remote Connections");
  assert.equal(
    await page.getByRole("button", { name: "Graphical Gateway" }).count(),
    0,
    "the gateway is for administrators",
  );
  await page.getByRole("button", { name: "Open Office desktop" }).click();
  const desktop = page.getByTestId("graphical");
  await desktop.waitFor();
  const launch = calls.find((c) => c.path === "/terminals");
  const body = JSON.parse(launch.body);
  assert.equal(body.connectionId, "d1");
  assert.ok(body.width >= 640 && body.height >= 480, "the size is sent");
  // Drawn: the desktop canvas takes the desktop's size and colour.
  await page.waitForFunction(() => {
    const c = document.querySelector('canvas[data-layer="desktop"]');
    if (!c || c.width !== 1024) return false;
    const [r, g, b] = c.getContext("2d").getImageData(10, 10, 1, 1).data;
    return r === 32 && g === 96 && b === 160;
  });
  // Input goes out as instructions; the first says the desktop is shown.
  assert.ok(sent[0].startsWith("3.nop;"), "nop first");
  await desktop.click({ position: { x: 40, y: 40 } });
  await desktop.press("a");
  await page.waitForFunction(() => true);
  await page.waitForTimeout(200);
  assert.ok(
    sent.some((s) => s.includes("5.mouse,")),
    "mouse sent",
  );
  assert.ok(
    sent.some((s) => s.includes("3.key,2.97,1.1;")),
    "key a down sent",
  );
  assert.ok(
    sent.some((s) => s.includes("4.sync,4.1000;")),
    "sync answered",
  );
  await shot(page, "remote-desktop-1440.png");
  // The clipboard and the file wait in the panel; nothing downloads.
  await page.getByRole("button", { name: "Clipboard And Files" }).click();
  assert.equal(
    await page.getByRole("textbox", { name: "From The Desktop" }).inputValue(),
    "hello from the desktop",
  );
  const save = page.getByRole("link", { name: "Save" });
  await save.waitFor();
  assert.equal(await save.getAttribute("download"), "report.txt");
  assert.deepEqual(downloads, [], "no automatic download");
  await page.getByRole("textbox", { name: "To The Desktop" }).fill("paste me");
  await page.getByRole("button", { name: "Send Text" }).click();
  await page.waitForTimeout(200);
  assert.ok(
    sent.some((s) => s.includes("9.clipboard,")),
    "clipboard sent",
  );
  await shot(page, "remote-desktop-files-1440.png");
  assert.deepEqual(errors, []);
  await context.close();
}

// An administrator: the gateway and the policy editor.
{
  const { context, page, calls, errors } = await session("admin");
  await open(page, errors, "#Remote%20connections", "Remote Connections");
  await page.getByRole("button", { name: "Graphical Gateway" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor();
  await dialog.getByText("Ready", { exact: true }).waitFor();
  assert.equal(
    await dialog
      .getByRole("option", { name: /guacd-public/ })
      .getAttribute("disabled"),
    "",
    "an exposed guacd cannot be chosen",
  );
  await shot(page, "graphical-gateway-1440.png");
  await dialog
    .getByRole("textbox", { name: "Gateway Network", exact: true })
    .fill("172.18.0.0/16");
  await dialog.getByRole("button", { name: "Save Gateway" }).click();
  await dialog.getByText("Saved.").waitFor();
  const put = calls.find(
    (c) => c.path === "/remote/gateway" && c.method === "PUT",
  );
  assert.equal(JSON.parse(put.body).sourceNetwork, "172.18.0.0/16");
  await dialog.getByRole("button", { name: "Close", exact: true }).click();

  await open(page, errors, "#Access%20policies", "Access Policies");
  await page.getByRole("button", { name: "New Policy" }).click();
  await page.getByRole("dialog").waitFor();
  await page.getByLabel("Play The Desktop's Sound").check();
  await page.getByLabel("Allow File Transfer").check();
  await page.getByLabel("Map A Drive (RDP)").waitFor();
  await page.getByLabel("Play The Desktop's Sound").scrollIntoViewIfNeeded();
  await shot(page, "policy-graphical-rights-1440.png");
  await page.getByRole("button", { name: "Cancel" }).click();

  // 390px: nothing wider than the screen.
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, errors, "#Remote%20connections", "Remote Connections");
  await page.getByRole("button", { name: "Graphical Gateway" }).click();
  await page.getByRole("dialog").waitFor();
  assert.ok(await fits(page), "the gateway dialog fits 390px");
  await shot(page, "graphical-gateway-390.png");
  await page.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Open Office desktop" }).click();
  await page.getByTestId("graphical").waitFor();
  await page.waitForFunction(
    () =>
      document.querySelector('canvas[data-layer="desktop"]')?.width === 1024,
  );
  assert.ok(await fits(page), "the desktop scales to fit 390px");
  await page.getByRole("button", { name: "Clipboard And Files" }).click();
  await shot(page, "remote-desktop-390.png");
  assert.deepEqual(errors, []);
  await context.close();
}

await browser.close();
console.log("Remote graphical sessions: all checks passed");
