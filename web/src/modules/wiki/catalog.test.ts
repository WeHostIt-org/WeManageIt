import { assert, test } from "../observe/lib/testing";
import { build, headingOf, summaryOf } from "./catalog";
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
