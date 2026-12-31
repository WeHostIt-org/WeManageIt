import { assert, test } from "../observe/lib/testing";
import {
  fromFile,
  fromPack,
  missing,
  packs,
  startOf,
  starts,
  taken,
  toFile,
} from "./packs";
import {
  commandName,
  fill,
  lineProblem,
  lineWith,
  makeHash,
  makeIn,
  newCommand,
  problems,
  type BuiltInCommand,
  startDesign,
  tabIn,
} from "./panel";

const id = "0b8f0c4e-7a0f-4d7e-9c56-1f2f3a4b5c6d";

test("a name chat apps take", () => {
  assert.equal(commandName("Clear Cache"), "clear-cache");
  assert.equal(commandName("2. Deploy Web!"), "deploy-web-");
  assert.equal(commandName("x".repeat(50)).length, 32);
});

test("addresses of the page", () => {
  assert.deepEqual(makeIn(makeHash("flow", id)), { kind: "flow", target: id });
  assert.equal(makeIn("#ChatOps?make=reply:" + id), null);
  assert.equal(makeIn("#ChatOps?make=action:../x"), null);
  assert.equal(tabIn("#ChatOps?tab=messages"), "messages");
  assert.equal(tabIn("#ChatOps?tab=nothing"), "overview");
  assert.equal(tabIn("#ChatOps?request=1"), "overview");
});

test("a new command is confirmed and starts from what it runs", () => {
  const c = newCommand(id, { kind: "action", target: id, name: "Clear Cache" });
  assert.deepEqual([c.name, c.kind, c.target], ["clear-cache", "action", id]);
});

test("fields in a design", () => {
  assert.equal(fill("{{ .a }} and {{.b}}", { ".a": "1" }), "1 and {{.b}}");
  assert.equal(startDesign("alert").buttons[0].kind, "ack");
});

const builtIn = [...Object.keys(starts), "oncall", "alerts", "updates"].map(
  (name): BuiltInCommand => ({
    name,
    group: name === "restart" ? "containers" : name,
    usage: name,
    help: name,
    waits: false,
    shared: ["deploy", "logs"].includes(name),
  }),
);

test("every pack and every start can be saved", () => {
  for (const p of packs) {
    const made = fromPack(p.commands, [], () => crypto.randomUUID());
    for (const c of made)
      assert.deepEqual(problems(c, made, builtIn), {}, p.name + " " + c.name);
  }
  for (const name of Object.keys(starts))
    assert.equal(
      lineProblem(
        { ...newCommand(id), kind: "shortcut", ...startOf(name) },
        builtIn,
      ),
      "",
      name,
    );
});

test("the line of a shortcut", () => {
  const c = { ...newCommand(id), kind: "shortcut" as const };
  assert.ok(lineProblem(c, builtIn));
  assert.ok(lineProblem({ ...c, reply: "explode" }, builtIn));
  assert.ok(lineProblem({ ...c, reply: "restart {x}" }, builtIn));
  assert.ok(
    lineProblem({ ...c, ...startOf("restart"), reply: "restart a/b" }, builtIn),
  );
  assert.equal(
    lineWith({ reply: "restart {a} {b}" }, { a: "web" }),
    "restart web {b}",
  );
});

test("a pack's names and what its channels lack", () => {
  const web = packs[1];
  const own = [{ ...newCommand(id), name: "backup_now" }];
  assert.deepEqual(taken(web, own, builtIn), ["backup-now"]);
  const connections = [
    {
      channels: [
        { id: "a", name: "Ops", commands: ["containers"] },
        { id: "b", name: "Other", commands: [] },
      ],
    },
  ] as never;
  const bounce = web.commands.filter((c) => c.name === "bounce");
  assert.deepEqual(missing(bounce, ["a"], connections, builtIn), []);
  assert.deepEqual(missing(bounce, ["b"], connections, builtIn), [
    "Other: Restart Containers",
  ]);
});

test("a file of commands", () => {
  const c = {
    ...newCommand(id, { kind: "action", target: id, name: "Clear" }),
    channels: ["x"],
    group: "g",
  };
  const raw = toFile([c]);
  assert.ok(!raw.includes("channels") && !raw.includes("group"));
  const [back] = fromFile(raw).commands;
  assert.deepEqual([back.name, back.target, back.off], ["clear", id, true]);
  assert.throws(() => fromFile("nothing"));
  assert.throws(() => fromFile(raw.replace('"version": 1', '"version": 2')));
  assert.throws(() => fromFile(raw.replace('"action"', '"shell"')));
});
