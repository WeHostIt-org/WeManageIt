import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { readOf } from "../lib/liststate-testing";
import type { Snapshot } from "../lib/pagecache";
import { Elapsed, knownCount, ListState, ReadStatus } from "./ListState";
import { LoadedImage, retrySource, type ImageLoad } from "./LoadedImage";
import { RouteLoading } from "./TopProgress";

const list = (snap: Partial<Snapshot<string[]>>) =>
  renderToStaticMarkup(
    <ListState
      read={readOf<string[]>(snap)}
      loading="Loading things…"
      empty={<p>No Things Yet</p>}
    >
      <p>rows</p>
    </ListState>,
  );

test("loading shows placeholders, announced, and no empty state", () => {
  const out = list({ loading: true });
  assert.match(out, /role="status" aria-busy="true"/);
  assert.match(out, /Loading things…/);
  assert.doesNotMatch(out, /No Things Yet|rows/);
});

test("empty and loaded follow the answer", () => {
  assert.match(list({ data: [] }), /No Things Yet/);
  assert.match(list({ data: ["a"] }), /<p>rows<\/p>/);
});

test("an error shows Retry and no empty state", () => {
  const out = list({ error: new Error("Down for now") });
  assert.match(out, /role="alert"[^>]*>Down for now/);
  assert.match(out, /<button type="button">Retry<\/button>/);
  assert.doesNotMatch(out, /No Things Yet|rows|last good data/);
});

test("a failed refresh keeps the rows and says how old they are", () => {
  const out = list({ data: ["a"], error: new Error("Down for now") });
  assert.match(out, /role="alert"/);
  assert.match(out, /role="status">Showing the last good data, as of /);
  assert.match(out, /Retry/);
  assert.match(out, /<p>rows<\/p>/);
});

test("other data being read keeps the rows and says Updating", () => {
  const out = list({ data: ["a"], loading: true, kept: true });
  assert.match(out, /role="status">.*Updating…/);
  assert.match(out, /Showing data as of/);
  assert.match(out, /<p>rows<\/p>/);
});

test("the live region is there before anything is said", () => {
  assert.match(
    renderToStaticMarkup(<ReadStatus read={readOf({ data: ["a"] })} />),
    /^<p class="read-updating small muted" role="status"><\/p>$/,
  );
});

test("a count is a number only once it is known", () => {
  assert.equal(knownCount(readOf(), undefined), "…");
  assert.equal(knownCount(readOf(), 0), "…");
  assert.equal(knownCount(readOf({ error: new Error("x") }), 0), "Unknown");
  assert.equal(knownCount(readOf({ data: [] }), 0), "0");
});

test("Elapsed is a timer, silent until a read starts", () => {
  assert.equal(renderToStaticMarkup(<Elapsed since={0} />), "");
  assert.match(
    renderToStaticMarkup(<Elapsed since={Date.now() - 3000} />),
    /<span role="timer">3 seconds<\/span>/,
  );
});

test("a held route skeleton takes its space from the start", () => {
  const out = renderToStaticMarkup(<RouteLoading label="Opening…" delayed />);
  assert.match(out, /class="loading-placeholder held"/);
  assert.match(out, /skeleton-table/);
});

test("an image shows pending, then a fallback when it fails", () => {
  const image = (state: ImageLoad["state"]): ImageLoad => ({
    src: "/a.png",
    state,
    settle: () => {},
    retry: () => {},
  });
  const html = (state: ImageLoad["state"]) =>
    renderToStaticMarkup(<LoadedImage image={image(state)} alt="A" />);
  assert.match(html("loading"), /class="skeleton /);
  assert.match(html("failed"), /Image Not Loaded/);
  assert.doesNotMatch(html("loaded"), /skeleton|Image Not Loaded/);
  assert.equal(retrySource("/a.png", 0), "/a.png");
  assert.equal(retrySource("/a.png?v=1", 2), "/a.png?v=1&retry=2");
});
