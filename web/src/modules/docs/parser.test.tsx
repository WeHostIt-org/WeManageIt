import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { DocsMarkdown } from "./render";
import { maxNesting, parse, type Block } from "../wiki/markdown";

// The shared Markdown reader takes time in proportion to the text, however
// it is written, and nests quotes and lists only so deep.

const view = { space: "ops", path: "a/b" };
const timed = (md: string) => {
  const start = Date.now();
  const html = renderToStaticMarkup(<DocsMarkdown source={md} view={view} />);
  return { ms: Date.now() - start, html };
};

// A busy CI runner makes a fixed time budget flaky, so each text is read at
// a quarter of its length and at full length (best of three each): linear
// work grows about four times, quadratic work about sixteen.
const best = (md: string) => Math.min(...[0, 1, 2].map(() => timed(md).ms));
const assertLinear = (unit: string, count: number, prefix = "") => {
  const quarter = Math.max(best(prefix + unit.repeat(count / 4)), 25);
  const full = best(prefix + unit.repeat(count));
  assert.ok(
    full < 300 || full < quarter * 8,
    `${prefix}${unit}… took ${quarter} ms for a quarter, ${full} ms in full`,
  );
};

test("emphasis that never closes is read in linear time", () => {
  assertLinear("*a ", 16000);
  assertLinear("_a ", 16000);
  assertLinear("~~a ", 16000);
  assertLinear("**a ", 12000);
  assertLinear("**_", 12000);
});

test("links and code that never close are read in linear time", () => {
  assertLinear("[", 40000);
  assertLinear("![", 20000);
  assertLinear("[a](", 10000);
  assertLinear("(", 40000, "[x](");
  assertLinear("`a ``b ", 8000);
});

test("emphasis still closes where it did", () => {
  const { html } = timed(
    "**name: *value*** and **Config.*** and *a **b** c* and ~~gone~~ and snake_case_word",
  );
  assert.ok(html.includes("<strong>name: <em>value</em></strong>"), html);
  assert.ok(html.includes("<strong>Config.*</strong>"), html);
  assert.ok(html.includes("<em>a <strong>b</strong> c</em>"), html);
  assert.ok(html.includes("<del>gone</del>"), html);
  assert.ok(html.includes("snake_case_word"), html);
});

const depthOf = (blocks: Block[]): number =>
  Math.max(
    0,
    ...blocks.map((b) =>
      b.t === "quote"
        ? 1 + depthOf(b.blocks)
        : b.t === "list"
          ? 1 + Math.max(0, ...b.items.map(depthOf))
          : 0,
    ),
  );

test("quotes and lists nest at most 32 deep; deeper is text", () => {
  const quote = parse(">".repeat(1000) + " x");
  assert.equal(depthOf(quote), maxNesting);
  const list = parse(
    Array.from({ length: 600 }, (_, i) => "  ".repeat(i) + "- x").join("\n"),
  );
  assert.ok(depthOf(list) <= maxNesting, `list depth ${depthOf(list)}`);
  for (const md of [
    ">".repeat(5000) + " x",
    Array.from({ length: 2000 }, (_, i) => "  ".repeat(i) + "- x").join("\n"),
  ]) {
    const { ms } = timed(md);
    assert.ok(ms < 3000, `nesting took ${ms} ms`);
  }
  // Shallow nesting is untouched.
  assert.equal(depthOf(parse("> > > x")), 3);
  assert.equal(depthOf(parse("- a\n  - b\n    - c")), 3);
});
