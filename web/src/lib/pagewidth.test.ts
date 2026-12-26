import { assert, test } from "../modules/observe/lib/testing";
import {
  detailWidths,
  openView,
  openViews,
  pageWidths,
  routeWidth,
  usualWidth,
  viewWidths,
  type PageWidth,
} from "./pagewidth";
import { pageAreas, pageTitle, type Page } from "./workspaces";

declare const require: (id: string) => any;
const fs = require("node:fs"),
  path = require("node:path"),
  cwd: string = require("node:process").cwd();
const web = [cwd, path.join(cwd, "web")].find((d: string) =>
  fs.existsSync(path.join(d, "src", "main.tsx")),
)!;
const read = (...file: string[]): string =>
  fs.readFileSync(path.join(web, ...file), "utf8").replaceAll("\r\n", "\n");

const classes: PageWidth[] = ["bounded", "wide", "full"];

// WMI-3125. The type of pageWidths says the same, but only while nobody
// casts around it.
test("every route has a width class", () => {
  const routes = [...Object.keys(pageAreas), "Settings"].sort();
  assert.deepEqual(Object.keys(pageWidths).sort(), routes);
  for (const [route, width] of Object.entries(pageWidths))
    assert.ok(classes.includes(width), route);
});

// The tabs of the detail pages, read from the lists that draw them.
test("every detail tab has a width class", () => {
  const files: Record<string, string[]> = {
    server: ["infrastructure", "ServerWorkspace.tsx"],
    stack: ["infrastructure", "StackWorkspace.tsx"],
    container: ["infrastructure", "ContainerWorkspace.tsx"],
    ssh: ["files", "SSHServerWorkspace.tsx"],
    // Workloads and pods share a file; a pod has every tab of both.
    pod: ["kubernetes", "KubeDetail.tsx"],
  };
  for (const [kind, file] of Object.entries(files)) {
    const source = read("src", "modules", ...file);
    const tabs = [
      ...source.matchAll(/\{\s*id: "([a-z0-9-]+)",\s*label: ["`(]/g),
    ].map((m) => m[1]);
    for (const tab of tabs)
      assert.ok(
        detailWidths[kind as keyof typeof detailWidths][tab],
        `${kind}/${tab}`,
      );
    assert.ok(tabs.length > 0, kind);
  }
});

test("the pages people named keep their class", () => {
  const width = (page: Page) => routeWidth({ page });
  for (const page of [
    "Actions",
    "Compose stacks",
    "Terminals",
    "Service logs",
    "Explore",
    "Work boards",
    "Backlog",
    "Content",
  ] as Page[])
    assert.equal(width(page), "full", page);
  for (const page of [
    "Containers",
    "Images",
    "Volumes",
    "Networks",
    "Hosts",
    "Vulnerabilities",
    "Executions",
    "Activity",
    "Alerts",
    "Backups",
  ] as Page[])
    assert.equal(width(page), "wide", page);
  for (const page of [
    "Infrastructure overview",
    "Overview",
    "Dashboard",
    "Settings",
    "Status pages",
  ] as Page[])
    assert.equal(width(page), "bounded", page);
});

// Switching tabs in a project must not change the size of the page.
test("every Work page has the same width", () => {
  const work = Object.entries(pageAreas).filter(([, area]) => area === "Work");
  assert.ok(work.length > 0);
  for (const [page] of work)
    assert.equal(routeWidth({ page: page as Page }), "full", page);
});

test("the layer on top decides the width", () => {
  const page: Page = "Actions";
  assert.equal(usualWidth, "bounded");
  // A page nobody declared, such as one an older link names.
  assert.equal(routeWidth({ page: "Retired" as Page }), "bounded");
  assert.equal(routeWidth({ page, wiki: true }), "bounded");
  assert.equal(routeWidth({ page, missing: true }), "bounded");
  const logs = { kind: "container", tab: "logs" } as const;
  assert.equal(routeWidth({ page: "Overview", detail: logs }), "full");
  assert.equal(
    routeWidth({ page, detail: { kind: "container", tab: "overview" } }),
    "bounded",
  );
  assert.equal(
    routeWidth({ page, detail: { kind: "container", tab: "new" as never } }),
    "bounded",
  );
  assert.equal(routeWidth({ page, detail: logs, wiki: true }), "bounded");
});

test("an open view widens its own layer, until it closes", () => {
  const width = (detail?: "overview") =>
    routeWidth({
      page: "Flows",
      detail: detail && { kind: "server", tab: detail },
      views: openViews(),
    });
  assert.equal(width(), "wide");
  const close = openView("page", "Flows/Editor");
  assert.equal(width(), "full");
  // The list keeps its editor open under a detail page.
  assert.equal(width("overview"), "bounded");
  const files = openView("detail", "Hosts/Files");
  assert.equal(width("overview"), "full");
  files();
  assert.equal(width("overview"), "bounded");
  close();
  assert.equal(width(), "wide");
});

test("every view is drawn by a page", () => {
  const source = fs
    .readdirSync(path.join(web, "src", "modules"), { recursive: true })
    .filter((f: string) => /\.tsx$/.test(f) && !/\.test\./.test(f))
    .map((f: string) => read("src", "modules", f))
    .join("\n");
  for (const view of Object.keys(viewWidths))
    assert.ok(source.includes(`<OpenView name="${view}" />`), view);
});

// DESIGN.md, Page Width, lists every page under its class.
test("DESIGN.md lists every page under its class", () => {
  const doc = read("..", "DESIGN.md");
  for (const width of classes) {
    const title = width[0].toUpperCase() + width.slice(1);
    const line = doc
      .split("\n")
      .find((l) => l.startsWith(`- **${title} pages:**`));
    const listed = Object.entries(pageWidths)
      .filter(([, w]) => w === width)
      .map(([p]) => pageTitle(p as Page))
      .sort();
    assert.equal(line, `- **${title} pages:** ${listed.join(", ")}.`);
  }
});
