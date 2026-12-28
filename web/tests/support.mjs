// Shared helpers for the browser suites in this folder.
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import https from "node:https";
import os from "node:os";
import path from "node:path";
import { pageAreas, navTitle, areaTitle } from "../src/lib/workspaces.ts";

// startGitServer serves a private Git repository, repo.git, over HTTPS with
// git http-backend, behind Basic authentication (reader / private-token).
// Its main branch has `commits` commits, oldest first. Core checks pushed
// commits against the real repository, so suites that send push deliveries
// need one. Needs git on PATH and the fixture certificate for 127.0.0.1.
export async function startGitServer({ certificate, key, commits = 1 }) {
  const work = fs.mkdtempSync(path.join(os.tmpdir(), "wmi-git-"));
  const source = path.join(work, "source");
  fs.mkdirSync(source);
  const env = {
    ...process.env,
    GIT_CONFIG_NOSYSTEM: "1",
    GIT_CONFIG_GLOBAL: path.join(work, "empty"),
  };
  const git = (...args) => {
    const r = spawnSync("git", args, { cwd: source, env });
    if (r.status !== 0) throw new Error(`git ${args}: ${r.stderr}`);
    return String(r.stdout).trim();
  };
  git("init", "-b", "main");
  git("config", "user.name", "Test");
  git("config", "user.email", "test@example.invalid");
  const shas = [];
  for (let i = 1; i <= commits; i++) {
    fs.writeFileSync(path.join(source, "README.md"), `commit ${i}\n`);
    git("add", ".");
    git("commit", "-m", `commit ${i}`);
    shas.push(git("rev-parse", "HEAD"));
  }
  git("clone", "--bare", source, path.join(work, "repo.git"));
  const server = https.createServer({ key, cert: certificate }, (req, res) => {
    const auth = Buffer.from(
      (req.headers.authorization || "").replace(/^Basic /, ""),
      "base64",
    ).toString();
    if (auth !== "reader:private-token") {
      res.writeHead(401, { "WWW-Authenticate": 'Basic realm="git"' });
      return res.end();
    }
    const url = new URL(req.url, "https://git");
    const cgi = spawn("git", ["http-backend"], {
      env: {
        ...env,
        GIT_PROJECT_ROOT: work,
        GIT_HTTP_EXPORT_ALL: "1",
        REQUEST_METHOD: req.method,
        PATH_INFO: decodeURIComponent(url.pathname),
        QUERY_STRING: url.search.slice(1),
        CONTENT_TYPE: req.headers["content-type"] || "",
        CONTENT_LENGTH: req.headers["content-length"] || "",
        HTTP_CONTENT_ENCODING: req.headers["content-encoding"] || "",
        GIT_PROTOCOL: req.headers["git-protocol"] || "",
        REMOTE_USER: "reader",
        REMOTE_ADDR: "127.0.0.1",
      },
    });
    req.pipe(cgi.stdin);
    let head = Buffer.alloc(0),
      started = false;
    cgi.stdout.on("data", (chunk) => {
      if (started) return res.write(chunk);
      head = Buffer.concat([head, chunk]);
      const end = head.indexOf("\r\n\r\n");
      if (end < 0) return;
      started = true;
      let status = 200;
      const headers = {};
      for (const line of head.slice(0, end).toString().split("\r\n")) {
        const [name, ...rest] = line.split(":");
        const value = rest.join(":").trim();
        if (name.toLowerCase() === "status") status = parseInt(value, 10);
        else headers[name] = value;
      }
      res.writeHead(status, headers);
      res.write(head.slice(end + 4));
    });
    cgi.stdout.on("end", () => res.end());
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  return {
    address: `https://127.0.0.1:${server.address().port}`,
    url: `https://127.0.0.1:${server.address().port}/repo.git`,
    commits: shas,
    close: () => {
      server.close();
      fs.rmSync(work, { recursive: true, force: true });
    },
  };
}

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");

// fieldLabel matches a form control's label exactly, with or without the
// " Required" marker that Field adds to the label of a required control
// (components/ui.tsx). Use it as page.getByLabel(fieldLabel("Name")) where
// an exact label lookup is wanted.
export function fieldLabel(name) {
  return new RegExp("^" + escape(name) + "( Required)?$");
}

// control matches a form control whose label holds name, in any case, but not
// the "?" beside it, whose own label is "Help: <name>".
export function control(name) {
  return new RegExp("^(?!Help: ).*" + escape(name), "is");
}

// createWorkspace finishes the first-run form, already filled in, and leaves
// the welcome page it opens for Operations Overview.
export async function createWorkspace(page) {
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await skipWelcome(page);
}

// skipWelcome leaves the welcome page, which opens at a person's first sign-in,
// for Operations Overview.
export async function skipWelcome(page) {
  await page.getByRole("button", { name: "Skip for Now", exact: true }).click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
}

// withoutDiskAlert leaves Core's own low disk space alert out of what page
// reads, so a suite that expects a quiet workspace does not depend on the free
// space of the machine it runs on. Every other alert still shows.
export async function withoutDiskAlert(page) {
  const disk = (alert) => alert.title?.startsWith("Data volume: ");
  const filter = (pattern, key) =>
    page.route(pattern, async (route) => {
      try {
        const response = await route.fetch();
        if (!response.ok()) return await route.fulfill({ response });
        const body = await response.json();
        body[key] = body[key].filter((alert) => !disk(alert));
        await route.fulfill({ response, json: body });
      } catch (error) {
        // The suite ended, or the page moved on, with this read under way.
        await route.abort().catch(() => {});
        if (!/closed|disposed/i.test(error.message)) throw error;
      }
    });
  await filter("**/api/attention", "items");
  await filter("**/api/health/instance", "alerts");
}

// openArea opens a workspace by its title ("Infrastructure"), from the new
// header or the classic one.
export async function openArea(page, title) {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button")
    // Its whole title: Infrastructure is also how another one begins.
    .filter({
      has: page.locator("strong", {
        hasText: new RegExp(
          "^\\s*" + escape(title) + "(\\s+You Are Here)?\\s*$",
          "i",
        ),
      }),
    })
    // A pinned workspace is listed twice.
    .first()
    .click();
}

// accountMenu opens the account menu, of either header.
export async function accountMenu(page) {
  await page.getByLabel(/^Account:/).click();
}

// signOut signs out from the account menu.
export async function signOut(page) {
  await accountMenu(page);
  await page.getByRole("button", { name: "Sign Out", exact: true }).click();
}

// openPage opens a page from the sidebar by its name there ("API",
// "Git Webhooks"), first switching to the page's workspace area when the
// sidebar is showing another one. The area comes from the app's own map
// (src/lib/workspaces.ts), so the suites follow pages that move area.
export async function openPage(page, name) {
  const nav = page.getByRole("navigation", {
    name: "Main navigation",
    exact: true,
  });
  // Some entries carry a count badge, e.g. "Environments 1".
  const button = nav.getByRole("button", {
    name: new RegExp("^" + escape(name) + "( \\d+)?$", "i"),
  });
  // Wait for the sidebar to render, after a reload say, before judging
  // which area it shows.
  await nav.getByRole("button").first().waitFor({ state: "attached" });
  if (!(await button.first().isVisible())) {
    const lower = name.toLowerCase();
    const key = Object.keys(pageAreas).find(
      (p) => p.toLowerCase() === lower || navTitle(p).toLowerCase() === lower,
    );
    if (!key) throw new Error(`openPage: no page named ${name}`);
    // On narrow screens the open drawer covers the area switcher.
    const close = page.getByRole("button", {
      name: "Close navigation",
      exact: true,
    });
    if (await close.isVisible()) await close.click();
    await openArea(page, areaTitle(pageAreas[key]));
    const open = page.getByRole("button", {
      name: "Open navigation",
      exact: true,
    });
    if (
      (await open.isVisible()) &&
      (await open.getAttribute("aria-expanded")) !== "true"
    )
      await open.click();
  }
  await button.first().click();
}
