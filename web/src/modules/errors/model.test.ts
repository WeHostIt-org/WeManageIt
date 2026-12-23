import { assert, test } from "../observe/lib/testing";
import {
  address,
  asText,
  blocks,
  listOf,
  listQuery,
  routeFrom,
  routeHash,
  stateText,
  type ErrorEvent,
  type Frame,
  type Issue,
} from "./model";

const frame = (name: string, inApp: boolean): Frame => ({
  function: name,
  file: name + ".js",
  line: 1,
  inApp,
});

test("the address keeps what was chosen and only that", () => {
  const r = routeFrom("#Errors?project=p1&status=ignored&q=a%26b");
  assert.equal(r.project, "p1");
  assert.equal(r.q, "a&b");
  assert.equal(r.days, "14");
  assert.equal(routeHash(r), "#Errors?project=p1&status=ignored&q=a%26b");
  assert.equal(routeHash({}), "#Errors");
  assert.equal(routeFrom("#Errorsx?project=p1").project, "");
  assert.equal(
    listQuery(r, 50),
    "limit=50&project=p1&status=ignored&days=14&sort=last&q=a%26b",
  );
});

test("a client library's address holds the key, the host and the number", () => {
  assert.equal(
    address("https://wmi.example.com:8443", 7, "abc"),
    "https://abc@wmi.example.com:8443/hooks/errors/7",
  );
});

test("a trace starts with the latest call and folds the libraries'", () => {
  const list = [frame("lib1", false), frame("a", true), frame("b", true)];
  assert.deepEqual(
    blocks(list, false).map((b) => [b.own, b.frames.map((f) => f.function)]),
    [
      [true, ["b", "a"]],
      [false, ["lib1"]],
    ],
  );
  assert.equal(blocks(list, true).length, 1);
  // With no call of its own, everything shows.
  assert.equal(blocks([frame("x", false)], false)[0].own, true);
});

test("an event reads like a log", () => {
  const e = {
    exceptions: [
      { type: "Inner", value: "x", frames: [] },
      { type: "Outer", value: "", frames: [frame("a", true)] },
    ],
  } as unknown as ErrorEvent;
  assert.equal(asText(e), "Outer\n    at a (a.js:1)\nCaused by: Inner: x");
});

test("an issue's state says what ends it", () => {
  const i = {
    status: "ignored",
    events: 5,
    ignoredEvents: 15,
    ignoredUntil: null,
    resolvedIn: "",
    nextRelease: false,
    regressedAt: null,
  } as unknown as Issue;
  assert.equal(stateText(i), "Ignored for 10 more events");
  assert.equal(
    stateText({ ...i, status: "resolved", nextRelease: true }),
    "Resolved in the next release",
  );
  assert.equal(stateText({ ...i, status: "unresolved" }), "Unresolved");
});

test("a list field takes one entry a line", () => {
  assert.deepEqual(listOf(" a b \n\nc\na b"), ["a b", "c"]);
});
