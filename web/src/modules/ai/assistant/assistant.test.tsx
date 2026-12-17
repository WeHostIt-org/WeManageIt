import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../../observe/lib/testing";
import { Markdown, linkKind, parseBlocks, parseInline } from "./markdown";
import { parseEvents } from "./store";
import { isShortcut } from "./AssistantButton";

const html = (text: string) => renderToStaticMarkup(<Markdown text={text} />);

test("replies cannot inject HTML", () => {
  const out = html(
    '<img src=x onerror="alert(1)"> <script>alert(1)</script> **<b>bold</b>**',
  );
  assert.doesNotMatch(out, /<img|<script|<b>/);
  assert.match(out, /&lt;script&gt;/);
});

test("remote images are never loaded", () => {
  const out = html("![chart](https://img.example.com/x.png?leak=secret)");
  assert.doesNotMatch(out, /<img/);
  assert.match(out, /Image not loaded: chart/);
  assert.match(out, /https:\/\/img\.example\.com\/x\.png\?leak=secret/);
});

test("outside links are shown plainly, without a referrer", () => {
  const out = html("[click here](https://evil.example.com/?d=abc)");
  assert.match(
    out,
    /click here <a[^>]*>https:\/\/evil\.example\.com\/\?d=abc<\/a>/,
  );
  assert.match(out, /rel="noopener noreferrer nofollow"/);
  assert.match(
    out,
    /referrerPolicy="no-referrer"|referrerpolicy="no-referrer"/,
  );
});

test("in-app links stay links, scripts never become one", () => {
  assert.equal(linkKind("#Containers"), "in-app");
  assert.equal(linkKind("https://example.com"), "outside");
  assert.equal(linkKind("javascript:alert(1)"), "refused");
  assert.equal(linkKind("data:text/html,x"), "refused");
  assert.equal(linkKind("//evil.example.com"), "refused");
  const out = html("[open](#Containers) and [x](javascript:alert(1))");
  assert.match(out, /<a href="#Containers">open<\/a>/);
  assert.doesNotMatch(out, /href="javascript/);
});

test("blocks: code, lists, headings and quotes", () => {
  const b = parseBlocks(
    "# Title\n\n- one\n- two\n\n1. first\n\n```sh\nrm -rf /\n```\n> note",
  );
  assert.deepEqual(
    b.map((x) => x.t),
    ["h", "list", "list", "code", "quote"],
  );
  const code = b[3];
  assert.ok(code.t === "code" && code.v === "rm -rf /" && code.lang === "sh");
});

test("snake_case and lone stars are text", () => {
  const i = parseInline("use wmi_alerts_list and 2 * 3 * 4");
  assert.deepEqual(i, [{ t: "text", v: "use wmi_alerts_list and 2 * 3 * 4" }]);
});

test("a long hostile reply parses in linear time", () => {
  const start = Date.now();
  parseBlocks("[".repeat(20000) + "*".repeat(20000) + "`".repeat(5000));
  assert.ok(Date.now() - start < 2000);
});

test("stream events are split, and a partial one waits", () => {
  const { events, rest } = parseEvents(
    'event: text\ndata: {"text":"Hel"}\n\nevent: text\ndata: {"text":"lo"}\n\nevent: done\ndata: {"mess',
  );
  assert.deepEqual(
    events.map((e) => (e.data as { text: string }).text),
    ["Hel", "lo"],
  );
  assert.equal(rest, 'event: done\ndata: {"mess');
  const bad = parseEvents("event: text\ndata: {broken\n\n");
  assert.equal(bad.events.length, 0);
});

test("the shortcut is Alt+Shift+A only", () => {
  const k = {
    altKey: true,
    shiftKey: true,
    ctrlKey: false,
    metaKey: false,
    code: "KeyA",
    key: "A",
  };
  assert.ok(isShortcut(k));
  assert.ok(!isShortcut({ ...k, ctrlKey: true }));
  assert.ok(!isShortcut({ ...k, shiftKey: false }));
  assert.ok(!isShortcut({ ...k, code: "KeyB", key: "B" }));
});
