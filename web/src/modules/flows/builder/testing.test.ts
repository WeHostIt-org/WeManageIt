// The Builder's testing helpers: listening for test events (listen.ts),
// the command bar's matching (CommandBar.tsx) and the chat stream reader
// (ChatView.tsx).
import { assert, test } from "../../observe/lib/testing";
import { absolute, curlFor, left } from "./listen";
import { matchCommands, type Command } from "./CommandBar";
import { readEvents } from "../../routes/ChatView";

test("left is the time left as m:ss, never below zero", () => {
  assert.equal(left(120_000, 0), "2:00");
  assert.equal(left(65_400, 0), "1:05");
  assert.equal(left(9_000, 0), "0:09");
  assert.equal(left(0, 5_000), "0:00");
});

test("absolute keeps full addresses and adds the origin to paths", () => {
  assert.equal(
    absolute("/webhook-test/orders", "https://core.example"),
    "https://core.example/webhook-test/orders",
  );
  assert.equal(
    absolute("https://hooks.example/x", "https://core.example"),
    "https://hooks.example/x",
  );
});

test("curlFor never fills in a token", () => {
  const post = curlFor(
    "https://c.example/webhook-test/orders/:id",
    "post",
    "token",
  );
  assert.equal(
    post,
    [
      `curl -X POST "https://c.example/webhook-test/orders/id"`,
      `  -H "Authorization: Bearer <webhook token>"`,
      `  -H "Content-Type: application/json" -d '{}'`,
    ].join(" \\\n"),
  );
  const get = curlFor("https://c.example/w", "GET", "none");
  assert.equal(get, `curl -X GET "https://c.example/w"`);
});

const noop = () => {};
const commands: Command[] = [
  { id: "save", group: "Actions", label: "Save", run: noop },
  {
    id: "tidy",
    group: "Actions",
    label: "Tidy Up",
    keywords: "layout arrange",
    run: noop,
  },
  { id: "test", group: "Actions", label: "Test Flow", run: noop },
  {
    id: "node:a",
    group: "Go to Node",
    label: "Fetch Orders",
    hint: "HTTP Request",
    run: noop,
  },
  {
    id: "node:b",
    group: "Go to Node",
    label: "Summarize",
    hint: "AI Agent",
    run: noop,
  },
  {
    id: "add:http",
    group: "Add Node",
    label: "HTTP Request",
    hint: "core",
    run: noop,
  },
  {
    id: "add:set",
    group: "Add Node",
    label: "Edit Fields",
    hint: "core",
    keywords: "set",
    run: noop,
  },
];
const ids = (q: string) => matchCommands(q, commands).map((c) => c.id);

test("an empty query shows the actions only", () => {
  assert.deepEqual(ids(""), ["save", "tidy", "test"]);
});

test("every word must match; nodes come first, then actions, then new nodes", () => {
  assert.deepEqual(ids("http"), ["node:a", "add:http"]);
  assert.deepEqual(ids("layout"), ["tidy"]);
  assert.deepEqual(ids("fetch ord"), ["node:a"]);
  assert.deepEqual(ids("set"), ["add:set"]);
  assert.deepEqual(ids("nothing like it"), []);
});

test("labels starting with the query come first in their group", () => {
  const list: Command[] = [
    { id: "x", group: "Actions", label: "Run Changed", run: noop },
    {
      id: "y",
      group: "Actions",
      label: "Test Chat",
      keywords: "run",
      run: noop,
    },
    { id: "z", group: "Actions", label: "Duplicate Run", run: noop },
  ];
  assert.deepEqual(
    matchCommands("run", list).map((c) => c.id),
    ["x", "z", "y"],
  );
});

test("readEvents splits server-sent events and keeps the rest", () => {
  const r = readEvents(
    'event: run\ndata: {"jobId":"j1"}\n\nevent: token\ndata: {"text":"Hel"}\n\nevent: tok',
  );
  assert.deepEqual(r.events, [
    { event: "run", data: '{"jobId":"j1"}' },
    { event: "token", data: '{"text":"Hel"}' },
  ]);
  assert.equal(r.rest, "event: tok");
  const next = readEvents(r.rest + 'en\ndata: {"text":"lo"}\n\n: ping\n\n');
  assert.deepEqual(next.events, [{ event: "token", data: '{"text":"lo"}' }]);
  assert.equal(next.rest, "");
});
