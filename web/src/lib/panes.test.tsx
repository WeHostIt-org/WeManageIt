import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import Splitter from "../components/Splitter";
import {
  clampSize,
  dragSize,
  keySize,
  paneNames,
  readPane,
  savePane,
} from "./panes";
import { sectionView, type SectionView } from "./sections";
import { workHeight } from "./workpane";

declare const require: (id: string) => any;

const bounds = { min: 10, max: 40, floor: 200 };

test("a dragged pane follows the pointer in proportion to its box", () => {
  // 100 of 2000 pixels is 5 percent.
  assert.equal(dragSize(20, 100, 1, 2000, bounds), 25);
  assert.equal(dragSize(20, -100, 1, 2000, bounds), 15);
  // A pane right of, or below, its splitter grows the other way.
  assert.equal(dragSize(20, -100, -1, 2000, bounds), 25);
  // It stops at its bounds.
  assert.equal(dragSize(20, 5000, 1, 2000, bounds), 40);
  assert.equal(dragSize(20, -5000, 1, 2000, bounds), 10);
});

test("a pane keeps its floor in a small box", () => {
  assert.equal(clampSize(14, 1000, bounds), 20);
  assert.equal(clampSize(14, 2000, bounds), 14);
  assert.equal(clampSize(14, 400, bounds), 50);
  // Not measured yet.
  assert.equal(clampSize(14, 0, bounds), 14);
});

test("the arrow keys, Home and End resize a pane", () => {
  const press = (key: string, shift = false, grow: 1 | -1 = 1) =>
    keySize(key, shift, 20, "vertical", grow, 2000, bounds);
  assert.equal(press("ArrowRight"), 21);
  assert.equal(press("ArrowLeft"), 19);
  assert.equal(press("ArrowRight", true), 25);
  assert.equal(press("ArrowRight", false, -1), 19);
  assert.equal(press("Home"), 10);
  assert.equal(press("End"), 40);
  assert.equal(press("ArrowUp"), null);
  assert.equal(press("Tab"), null);
  const rows = (key: string) =>
    keySize(key, false, 20, "horizontal", -1, 2000, bounds);
  assert.equal(rows("ArrowUp"), 21);
  assert.equal(rows("ArrowDown"), 19);
  assert.equal(rows("ArrowLeft"), null);
  // From the size that shows, not from one below the floor.
  assert.equal(
    keySize("ArrowRight", false, 14, "vertical", 1, 1000, bounds),
    21,
  );
});

test("the splitter is a focusable separator that says its size", () => {
  const html = renderToStaticMarkup(
    <Splitter
      label="Resize the results"
      orientation="horizontal"
      value={32}
      min={15}
      max={60}
      floor={160}
      grow={-1}
      onChange={() => {}}
    />,
  );
  for (const attribute of [
    'role="separator"',
    'tabindex="0"',
    'aria-label="Resize the results"',
    'aria-orientation="horizontal"',
    'aria-valuenow="32"',
    'aria-valuemin="15"',
    'aria-valuemax="60"',
  ])
    assert.ok(html.toLowerCase().includes(attribute.toLowerCase()), attribute);
});

test("a size is kept with the account, and in the browser per person", () => {
  const g = globalThis as any,
    before = [g.localStorage, g.window, g.fetch],
    kept: Record<string, string> = {},
    sent: any[] = [];
  g.localStorage = {
    getItem: (k: string) => kept[k] ?? null,
    setItem: (k: string, v: string) => (kept[k] = v),
  };
  g.window = { dispatchEvent: () => true };
  g.fetch = (url: string, init: any) => {
    sent.push([url, init.method, JSON.parse(init.body)]);
    return new Promise(() => {});
  };
  try {
    savePane("scripts/list", "u1", 22.5);
    savePane("scripts/results", "u1", 45);
    // Only the pane that moved is sent; Core keeps the others.
    assert.deepEqual(
      sent.map(([url, method, body]) => [url, method, body.panes]),
      [
        ["/api/me/sections", "PUT", { "scripts/list": 22.5 }],
        ["/api/me/sections", "PUT", { "scripts/results": 45 }],
      ],
    );
    assert.equal(sectionView().panes?.["scripts/list"], 22.5);
    assert.equal(sectionView().panes?.["scripts/results"], 45);
    const none = { hidden: [], sidebarCollapsed: false, locks: {} };
    // The account's size first, then this browser's, then the usual one.
    const account = {
      ...none,
      panes: { "scripts/list": 30 },
    } as SectionView;
    assert.equal(readPane(account, "scripts/list", "u1", 14), 30);
    assert.equal(readPane(none, "scripts/list", "u1", 14), 22.5);
    assert.equal(readPane(none, "scripts/list", "u2", 14), 14);
    kept["wmi.pane.scripts/list.u1"] = "wide";
    assert.equal(readPane(none, "scripts/list", "u1", 14), 14);
  } finally {
    [g.localStorage, g.window, g.fetch] = before;
  }
});

test("Core accepts the same panes", () => {
  const fs = require("node:fs"),
    path = require("node:path"),
    cwd: string = require("node:process").cwd();
  const file = [path.join(cwd, ".."), cwd]
    .map((d) => path.join(d, "internal", "sections", "sections.go"))
    .find((f: string) => fs.existsSync(f));
  assert.ok(file, "sections.go");
  const list = /var PaneNames = \[\]string\{([^}]*)\}/.exec(
    fs.readFileSync(file, "utf8"),
  )![1];
  assert.deepEqual(
    [...list.matchAll(/"([^"]+)"/g)].map((m) => m[1]).sort(),
    [...paneNames].sort(),
  );
});

test("a working pane takes the room under it, never less than its least", () => {
  assert.equal(workHeight(200, 1080, 30, 480), 850);
  assert.equal(workHeight(900, 1080, 30, 480), 480);
});
