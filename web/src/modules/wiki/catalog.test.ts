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

test("every section has one short line of its own", () => {
  const lines = [
    ...spec.sections.map((s) => s.description),
    spec.flowNodes.description,
  ];
  for (const l of lines) {
    // A card shows it whole.
    assert.ok(l.length > 20 && l.length <= 90, l);
    assert.ok(/^[A-Z].*[^.…]\.$/.test(l), l);
  }
  assert.equal(new Set(lines).size, lines.length);
});

test("sections have an address that no document takes", () => {
  const { sections, docs } = build({
    "PLUGINS.md": fenced + "# Plugins\n",
    "NEW.md": fenced,
  });
  const by = (slug: string) => sections.find((s) => s.slug === slug)!;
  assert.ok(by("integrations").description);
  // Documents nobody has placed share no subject.
  assert.equal(by("more").description, "");
  assert.ok(!docs.some((d) => d.slug === wikiSection));
  assert.ok(
    !spec.sections.some((s) =>
      s.entries.some((e) => e.file.toLowerCase() === wikiSection + ".md"),
    ),
  );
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

test("readable shows an alert as a quote that starts with its title", () => {
  assert.equal(
    readable("> [!warning] Read This\n> Text\n\n> [!NOTE]\n> More"),
    "> **Read This**\n>\n> Text\n\n> **Note**\n>\n> More",
  );
  assert.equal(readable("```\n> [!NOTE]\n```"), "```\n> [!NOTE]\n```");
});
