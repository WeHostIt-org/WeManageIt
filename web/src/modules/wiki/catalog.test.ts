import { assert, test } from "../observe/lib/testing";
import { build, headingOf, readable, summaryOf } from "./catalog";
import { wikiSection } from "../../lib/wiki";
import spec from "./catalog-spec.json";

const fenced = [
  "Some opening words that are long enough to be read as a summary.",
  "",
  "```sh",
  "# Include the tests:",
  "make test",
  "```",
  "",
].join("\n");

test("a # line inside a code block is not a page's title", () => {
  assert.equal(headingOf(fenced), undefined);
  assert.equal(headingOf(fenced + "# Real Title\n"), "Real Title");
  assert.equal(headingOf("~~~\n```\n# no\n~~~\n# Yes\n"), "Yes");
  assert.equal(
    summaryOf(fenced),
    "Some opening words that are long enough to be read as a summary.",
  );
});

test("the Introduction has its own title and summary", () => {
  const { docs } = build({
    "README.md": fenced,
    "GIT.md": fenced + "# Git\n\nHow repositories are kept in step with it.\n",
    "NEW.md": fenced,
  });
  const by = (slug: string) => docs.find((d) => d.slug === slug)!;
  assert.equal(by("introduction").title, "Introduction to WeManageIt");
  assert.ok(by("introduction").summary.startsWith("What WeManageIt does"));
  assert.equal(by("git").title, "Git");
  assert.equal(by("new").title, "NEW.md");
});

test("every page in the catalog has a label", () => {
  for (const s of spec.sections)
    for (const e of s.entries) assert.ok(e.label, e.file);
});

test("a section is described by its lead, and unplaced pages by nothing", () => {
  const { sections, docs } = build({
    "GIT.md":
      "# Git\n\nHow repositories are kept in step with their remotes.\n",
    "PLUGINS.md":
      "# Plugins\n\nPlugins add integrations to the application itself.\n",
    "NEW.md": "# New\n\nA page nobody has given a place in the catalog yet.\n",
  });
  const by = (slug: string) => sections.find((s) => s.slug === slug)!;
  assert.equal(
    by("integrations").description,
    "Plugins add integrations to the application itself.",
  );
  assert.equal(by("more").description, "");
  // #wiki/section/<section> is the sections' own address.
  assert.ok(!docs.some((d) => d.slug === wikiSection));
});

test("every lead is a document of the catalog", () => {
  const files = spec.sections.flatMap((s) => s.entries.map((e) => e.file));
  for (const s of spec.sections as { title: string; lead?: string }[])
    if (s.lead) assert.ok(files.includes(s.lead), s.title);
  assert.ok(!files.some((f) => f.toLowerCase() === wikiSection + ".md"));
});

test("readable drops HTML the reader would show as tags, but not in code", () => {
  const code = "```html\n<div>\n<!-- kept -->\n</div>\n```";
  assert.equal(
    readable(
      '<div align="center">\n\n<img src="x">\n\n</div>\n\n<!-- one\ntwo -->\nText <host>.\n' +
        code,
    ).trim(),
    "Text <host>.\n" + code,
  );
  assert.equal(
    readable(
      "<details>\n<summary><b>Status</b>: Uptime</summary>\n\n- One\n\n</details>",
    ).replace(/\n+/g, "\n"),
    "\n### Status: Uptime\n- One\n",
  );
});
