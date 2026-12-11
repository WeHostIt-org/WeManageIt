import { assert, test } from "../observe/lib/testing";
import { KEEP, apply, consoleReach, start, statusTone } from "./consoleState";

test("the review says where a console may connect", () => {
  const c = {
    id: "s",
    label: "Console",
    open: "o",
    right: "r",
    enabledBy: "e",
  };
  assert(
    consoleReach(c) === "Console, to the connection's own address only",
    "own address only",
  );
  assert(
    consoleReach({ ...c, ports: [443, 8080] }).includes("ports 443, 8080"),
    "declared ports named",
  );
});

test("console frames fold into the page's state", () => {
  let s = apply(start, { type: "ready", input: false }, false);
  assert(s.phase === "open" && !s.input, "ready without input");
  s = apply(s, { type: "output", lines: ["a", "b"] }, false);
  assert(s.lines.join() === "a,b", "lines shown");
  s = apply(s, { type: "output", lines: ["c"] }, true);
  assert(
    s.lines.join() === "a,b" && s.held.join() === "c",
    "held while paused",
  );
  s = apply(s, { type: "status", text: "running" }, false);
  assert(statusTone(s.status) === "good", "running is good");
  s = apply(s, { type: "closed", message: "Gone" }, false);
  assert(s.phase === "closed" && s.note === "Gone" && !s.input, "closed");
});

test("the console keeps a bounded number of lines", () => {
  const many = Array.from({ length: KEEP + 50 }, (_, i) => String(i));
  const s = apply(start, { type: "output", lines: many }, false);
  assert(s.lines.length === KEEP && s.lines[0] === "50", "oldest dropped");
});
