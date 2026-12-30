import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { assert, test } from "../../observe/lib/testing";
import {
  add,
  bottom,
  duplicate,
  Engine,
  nameProblem,
  place,
  remove,
  rename,
  type Component,
  type Definition,
  type Host,
} from "../../../../../internal/appbuild/visual/engine";
import { matching, parseDefinition, suggestions } from "./model";

const def = (p: Partial<Definition> = {}): Definition => ({
  version: 1,
  components: [],
  queries: [],
  state: {},
  ...p,
});
const box = (
  id: string,
  x: number,
  y: number,
  w: number,
  h: number,
  more: Partial<Component> = {},
): Component => ({ id, type: "text", x, y, w, h, ...more });
const at = (list: Component[], id: string) => {
  const c = list.find((c) => c.id === id)!;
  return [c.x, c.y, c.w, c.h].join(",");
};
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

function engine(d: Definition, host: Partial<Host> = {}) {
  const seen = {
    messages: [] as string[],
    urls: [] as Record<string, string>[],
  };
  const e = new Engine(
    d,
    {
      user: { username: "ada", groups: ["shop"] },
      workspace: { name: "Shop" },
      url: { path: "/apps/x", query: { tab: "open" } },
    },
    {
      runQuery: async () => null,
      setUrl: (q) => void seen.urls.push(q),
      message: (t) => void seen.messages.push(t),
      openLink: () => undefined,
      ...host,
    },
  );
  return { e, seen };
}

test("a component pushes what it lands on down, and nothing overlaps", () => {
  const list = [
    box("a", 0, 0, 6, 2),
    box("b", 6, 0, 6, 2),
    box("c", 0, 2, 12, 2),
  ];
  const moved = place(list, "b", { x: 0, y: 0 });
  assert.equal(at(moved, "b"), "0,0,6,2");
  assert.equal(at(moved, "a"), "0,2,6,2");
  assert.equal(at(moved, "c"), "0,4,12,2");
  // Outside the page there is nowhere to go.
  assert.equal(at(place(list, "a", { x: 40, w: 90, h: 0 }), "a"), "0,0,12,1");
});

test("containers hold components, but never themselves", () => {
  let d = def();
  const card = add(d, "card");
  d = card.def;
  const inside = add(d, "button", { parent: card.id });
  d = inside.def;
  assert.equal(d.components.find((c) => c.id === inside.id)!.parent, card.id);
  assert.equal(place(d.components, card.id, { parent: card.id }), d.components);
  const copy = duplicate(d, card.id);
  assert.equal(copy.def.components.length, 4);
  const child = copy.def.components.find((c) => c.parent === copy.id)!;
  assert.ok(
    child.id !== inside.id,
    "what is inside is copied under a new name",
  );
  assert.equal(remove(copy.def, card.id).components.length, 2);
  assert.equal(bottom(d.components), d.components[0].h);
});

test("names are free, and a new name reaches every formula", () => {
  const d = def({
    components: [
      box("filter", 0, 0, 3, 2, { type: "select" }),
      box("title", 0, 2, 3, 1, {
        props: { text: "filter is {{filter.value}}" },
        shown: "filter.value != 'filter'",
        events: { click: [{ do: "run", query: "getOrders" }] },
      }),
    ],
    queries: [
      {
        id: "getOrders",
        kind: "script",
        target: "filter",
        args: { status: { expr: "filter.value + x.filter" } },
      },
    ],
  });
  assert.ok(nameProblem(d, "filter"));
  assert.ok(nameProblem(d, "state"));
  assert.ok(nameProblem(d, "1st"));
  assert.equal(nameProblem(d, "status"), "");
  let next = rename(d, "filter", "status");
  assert.equal(next.components[1].props!.text, "filter is {{status.value}}");
  assert.deepEqual(next.queries[0].args!.status, {
    expr: "status.value + x.filter",
  });
  assert.equal(next.queries[0].target, "filter");
  next = rename(next, "getOrders", "orders");
  assert.deepEqual(next.components[1].events!.click, [
    { do: "run", query: "orders" },
  ]);
});

test("formulas read components, state and where the app is used", () => {
  const { e } = engine(
    def({
      state: { count: 2 },
      components: [
        box("name", 0, 0, 3, 2, {
          type: "textInput",
          props: { value: "{{user.username}}" },
        }),
        box("hello", 0, 2, 3, 1, {
          props: {
            text: "Hi {{name.value}}, {{state.count * 2}} in {{workspace.name}}",
          },
        }),
        box("loop", 0, 3, 3, 1, {
          type: "textInput",
          props: { value: { expr: "loop.value" } },
        }),
      ],
    }),
  );
  const hello = e.component("hello")!;
  assert.equal(e.prop(hello, "text"), "Hi ada, 4 in Shop");
  e.setLocal("name", "value", "Grace");
  assert.equal(e.prop(hello, "text"), "Hi Grace, 4 in Shop");
  assert.equal(e.evaluate("url.query.tab"), "open");
  assert.equal(e.evaluate("user.groups.includes('shop')"), true);
  assert.ok(e.propError(e.component("loop")!, "value") !== undefined);
  assert.equal(e.prop(e.component("loop")!, "value"), "");
});

test("queries run when the page opens and when their inputs change", async () => {
  const runs: unknown[] = [];
  const { e } = engine(
    def({
      components: [
        box("filter", 0, 0, 3, 2, { type: "select", props: { value: "open" } }),
      ],
      queries: [
        {
          id: "init",
          kind: "code",
          code: "state.day = 'monday'",
          onLoad: true,
        },
        {
          id: "orders",
          kind: "script",
          onLoad: true,
          onChange: true,
          args: {
            status: { expr: "filter.value" },
            day: { expr: "state.day" },
          },
        },
        {
          id: "asked",
          kind: "script",
          args: { status: { expr: "filter.value" } },
        },
      ],
    }),
    {
      runQuery: async (q, args) => {
        runs.push([q.id, args]);
        return [args];
      },
    },
  );
  await e.start();
  assert.deepEqual(runs, [["orders", { status: "open", day: "monday" }]]);
  e.setLocal("filter", "value", "done");
  await wait(220);
  assert.deepEqual(runs.at(-1), ["orders", { status: "done", day: "monday" }]);
  assert.equal(runs.length, 2);
  e.stop();
});

test("only the newest answer of a query is kept", async () => {
  const answers: ((v: unknown) => void)[] = [];
  const { e } = engine(def({ queries: [{ id: "slow", kind: "script" }] }), {
    runQuery: () => new Promise((r) => answers.push(r)),
  });
  const first = e.run("slow"),
    second = e.run("slow");
  answers[1]("new");
  await second;
  answers[0]("old");
  await first;
  assert.equal(e.query("slow").result, "new");
});

test("a query that keeps changing its own input is stopped", async () => {
  let runs = 0;
  const { e } = engine(
    def({
      state: { n: 0 },
      queries: [
        {
          id: "loop",
          kind: "script",
          onLoad: true,
          onChange: true,
          args: { n: { expr: "state.n" } },
          success: [{ do: "code", code: "state.n = state.n + 1" }],
        },
      ],
    }),
    { runQuery: async () => ++runs },
  );
  await e.start();
  await wait(4500);
  e.stop();
  assert.ok(runs <= 22, `ran ${runs} times`);
  assert.ok(e.query("loop").error?.includes("keeps starting itself"));
});

test("steps follow each other and stop at a query that fails", async () => {
  const { e, seen } = engine(
    def({
      state: { saved: false },
      components: [
        box("ask", 0, 0, 6, 6, { type: "dialog" }),
        box("save", 0, 6, 3, 1, {
          type: "button",
          events: {
            click: [
              { do: "open", dialog: "ask" },
              { do: "url", query: { tab: "", id: { expr: "7" } } },
              { do: "run", query: "bad" },
              { do: "state", name: "saved", value: true },
            ],
          },
        }),
      ],
      queries: [
        {
          id: "bad",
          kind: "script",
          failure: [{ do: "message", text: "No: {{bad.error}}", tone: "bad" }],
        },
      ],
    }),
    { runQuery: () => Promise.reject(new Error("out of stock")) },
  );
  await e.emit("save", "click");
  assert.equal(e.output("ask", "open"), true);
  assert.deepEqual(seen.urls, [{ id: "7" }]);
  assert.deepEqual(seen.messages, ["No: out of stock"]);
  assert.equal(e.evaluate("state.saved"), false);
});

test("the builder offers names that fit what is typed", () => {
  const d = def({
    components: [box("ordersTable", 0, 0, 3, 2, { type: "table" })],
    queries: [{ id: "getOrders", kind: "script" }],
    state: { count: 0 },
  });
  const names = suggestions(d, {
    ordersTable: { selected: { id: 1, name: "x" } },
  });
  assert.ok(names.includes("ordersTable.selected.id"));
  assert.ok(names.includes("getOrders.result"));
  assert.ok(names.includes("state.count"));
  assert.equal(matching(names, "1 + ord")[0].startsWith("ordersTable"), true);
  assert.ok(parseDefinition("{}").error);
  assert.ok(parseDefinition(undefined).error);
  assert.equal(parseDefinition(JSON.stringify(d)).error, "");
});

// scripts/vendor-app-react.mjs copies React for drag-and-drop apps.
test("drag-and-drop apps run the React the web app uses", () => {
  const read = (p: string) => readFileSync(resolve(process.cwd(), p), "utf8");
  assert.equal(
    read("../internal/appbuild/visual/vendor/VERSION").trim(),
    JSON.parse(read("node_modules/react/package.json")).version,
    "run node scripts/vendor-app-react.mjs",
  );
});
