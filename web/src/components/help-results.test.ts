import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { test } from "../modules/observe/lib/testing";

const src = path.join(process.cwd(), "src");
// Explanations that happen to come from a field called note.
const explanations = ["modules/databases/Connection.tsx: detail.setup.note"];

test("with Help off, a status written as help text still shows", () => {
  const css = fs.readFileSync(path.join(src, "accessibility.css"), "utf8");
  const hide =
    /data-help="off"\]\s+\.help-text(\S*(?:\s*\[role="alert"\]\)\))?)\s*\{\s*display: none/.exec(
      css,
    );
  assert.ok(hide, "the rule that hides help text");
  assert.match(hide[1], /:not\(\[role="status"\], \[role="alert"\]\)/);
});

test("no result is plain help text, which Help off hides", () => {
  const found: string[] = [];
  for (const entry of fs.readdirSync(src, { recursive: true })) {
    const name = String(entry).replaceAll("\\", "/");
    if (!name.endsWith(".tsx") || name.endsWith(".test.tsx")) continue;
    const text = fs.readFileSync(path.join(src, name), "utf8");
    // An element with nothing but one value in it, or a plain "Saved."
    for (const m of text.matchAll(
      /<(p|span|small|div)\b([^<>]*)>\s*(?:\{([\w.]+)\}|((?:Saved|Sent|Done)\b[^<{]{0,20}))\s*<\/\1>/g,
    )) {
      const [, , attributes, value = "", words = ""] = m;
      if (!/\bhelp-text\b/.test(attributes)) continue;
      if (/role="(status|alert)"/.test(attributes)) continue;
      const result =
        words !== "" ||
        /(^|\.)(saved|said|done|sent|notice|problem|note|message|error|text)$/i.test(
          value,
        );
      const at = `${name}: ${value || words.trim()}`;
      if (result && !explanations.includes(at)) found.push(at);
    }
  }
  assert.deepEqual(found, []);
});
