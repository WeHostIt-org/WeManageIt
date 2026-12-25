import { assert, test } from "../observe/lib/testing";
import {
  attachedImage,
  blockText,
  insertAt,
  issueView,
  linkText,
  prefixLines,
  wrapText,
} from "./markdownEdit";

const id = "0dd8f30c-3f2f-4f24-9681-f8d8cde1c48c";

test("only images attached to issues load", () => {
  assert.equal(
    issueView.images(`/api/work/attachments/${id}?inline=true`),
    true,
  );
  for (const src of [
    "https://example.com/a.png",
    `//example.com/api/work/attachments/${id}?inline=true`,
    `/api/work/attachments/${id}`,
    `/api/work/attachments/${id}?inline=true&x=1`,
    `/api/work/issues/${id}`,
  ])
    assert.equal(issueView.images(src), false, src);
  const md = attachedImage(id, "Screen [1].png");
  assert.equal(md, `![Screen 1](/api/work/attachments/${id}?inline=true)`);
});

test("marks wrap the selection or a word to write over", () => {
  assert.deepEqual(wrapText({ text: "a big day", from: 2, to: 5 }, "**", "x"), {
    text: "a **big** day",
    from: 4,
    to: 7,
  });
  assert.deepEqual(wrapText({ text: "", from: 0, to: 0 }, "`", "code"), {
    text: "`code`",
    from: 1,
    to: 5,
  });
});

test("line marks reach every selected line", () => {
  const s = prefixLines(
    { text: "one\ntwo\nthree", from: 1, to: 5 },
    (n) => `${n + 1}. `,
  );
  assert.equal(s.text, "1. one\n2. two\nthree");
  assert.equal(
    prefixLines({ text: "one", from: 0, to: 0 }, () => "- ").text,
    "- one",
  );
});

test("blocks stand apart and links are safe", () => {
  const s = { text: "Before", from: 6, to: 6 };
  assert.equal(insertAt(s, blockText(s, "---")).text, "Before\n\n---\n");
  assert.equal(
    linkText("Docs", "example.com/a b"),
    "[Docs](https://example.com/a%20b)",
  );
  assert.equal(
    linkText("", "https://example.com"),
    "[https://example.com](https://example.com)",
  );
  assert.equal(linkText("x", " "), "");
});
