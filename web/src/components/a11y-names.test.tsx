// Names and roles that screen readers depend on: tab strips, dialogs, icon
// buttons and tables. tests/a11y-shell.mjs checks focus in a real browser.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { Modal } from "./ui";
import { Tabs } from "./workspace";
import { LoadingPlaceholder } from "./Skeleton";
declare const require: (id: string) => any;
const fs = require("node:fs");
const path = require("node:path");

test("a tab strip is named, has one tab stop and names its panel", () => {
  const out = renderToStaticMarkup(
    <Tabs
      label="Server"
      active="b"
      onChange={() => {}}
      tabs={[
        { id: "a", label: "Overview" },
        { id: "b", label: "Disks" },
      ]}
    >
      <p>Disks here</p>
    </Tabs>,
  );
  assert.match(out, /role="tablist" aria-label="Server"/);
  const tabs = out.match(/<button[^>]*role="tab"[^>]*>/g) ?? [];
  assert.equal(tabs.length, 2);
  assert.equal(tabs.filter((t) => /tabindex="0"/.test(t)).length, 1);
  const chosen = tabs.find((t) => /aria-selected="true"/.test(t))!;
  assert.match(chosen, /tabindex="0"/);
  const [, id] = /id="([^"]+)"/.exec(chosen)!;
  const [, panel] = /aria-controls="([^"]+)"/.exec(chosen)!;
  const body = out.match(/<div[^>]*role="tabpanel"[^>]*>/)![0];
  assert(body.includes(`id="${panel}"`), "the tab controls the panel");
  assert(body.includes(`aria-labelledby="${id}"`), "the tab names the panel");
});

test("a dialog is named by its title and closes with a named button", () => {
  const out = renderToStaticMarkup(
    <Modal title="Edit Server" onClose={() => {}}>
      <p>Fields</p>
    </Modal>,
  );
  const [, id] = /<dialog[^>]*aria-labelledby="([^"]+)"/.exec(out)!;
  assert(out.includes(`<h2 id="${id}">Edit Server</h2>`), "titled");
  assert.match(out, /<button[^>]*aria-label="Close dialog"/);
});

test("a placeholder says what is loading", () => {
  assert.match(
    renderToStaticMarkup(<LoadingPlaceholder label="Loading servers…" />),
    /role="status" aria-busy="true" aria-label="Loading servers…"/,
  );
});

const files = (dir: string): string[] =>
  fs
    .readdirSync(dir, { withFileTypes: true })
    .flatMap((e: any) =>
      e.isDirectory()
        ? files(path.join(dir, e.name))
        : /(?<!\.test)\.tsx$/.test(e.name)
          ? [path.join(dir, e.name)]
          : [],
    );

// An opening tag, whose attributes may hold arrow functions.
const tags = (source: string, name: string) =>
  source.match(new RegExp(`<${name}\\b(?:[^<>]|=>|<(?!/))*?[^=]>`, "g")) ?? [];

test("every icon button in the app has a name", () => {
  const bare: string[] = [];
  let seen = 0;
  for (const f of files("src"))
    for (const tag of tags(fs.readFileSync(f, "utf8"), "button")) {
      if (!/className="[^"]*\bicon-button\b/.test(tag)) continue;
      seen++;
      if (!/aria-label|aria-labelledby|title=|\{\.\.\./.test(tag))
        bare.push(`${f}: ${tag.replace(/\s+/g, " ").slice(0, 120)}`);
    }
  assert(seen > 50, "found the icon buttons");
  assert.deepEqual(bare, []);
});

test("nothing takes a place of its own in the focus order", () => {
  const out: string[] = [];
  for (const f of files("src"))
    if (/tabIndex=(\{[1-9]|"[1-9])/.test(fs.readFileSync(f, "utf8")))
      out.push(f);
  assert.deepEqual(out, []);
});
