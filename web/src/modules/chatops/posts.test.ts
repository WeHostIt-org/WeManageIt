import { assert, test } from "../observe/lib/testing";
import { tabIn } from "./panel";
import { newPost, partNames, partsIn, postProblem, whenWords } from "./posts";

test("when a post goes out", () => {
  const board = newPost("board", "c"),
    report = newPost("report", "c");
  assert.equal(whenWords(board), "Updates every minute");
  assert.equal(whenWords({ ...board, every: 5 }), "Updates every 5 minutes");
  assert.equal(whenWords(report), "Weekdays at 08:00");
  assert.equal(
    whenWords({ ...report, when: "weekly", day: 5, time: "16:00" }),
    "Every Friday at 16:00",
  );
  assert.equal(
    whenWords({ ...report, when: "shift", time: "" }),
    "When the on-call shift changes",
  );
  assert.equal(tabIn("#ChatOps?tab=posts"), "posts");
});

test("what a post still needs", () => {
  const p = newPost("report");
  assert.equal(postProblem(p), "Choose a channel.");
  const ok = { ...p, channel: "c" };
  assert.equal(postProblem(ok), "");
  assert.equal(ok.parts.length, partNames.report.length);
  assert.equal(postProblem({ ...ok, time: "" }), "Set a time.");
  assert.equal(postProblem({ ...ok, time: "", when: "shift" }), "");
  assert.ok(postProblem({ ...ok, parts: [] }).startsWith("Choose at least"));
  assert.ok(postProblem({ ...ok, chosen: true }).startsWith("Choose at least"));
});

test("an incident room starts with threads for serious incidents", () => {
  const p = newPost("room", "c");
  assert.equal(postProblem(p), "");
  assert.equal(whenWords(p), "Critical and Major Incidents");
  assert.equal(p.own, false);
  assert.ok(!p.parts.includes("people"));
  assert.equal(
    postProblem({ ...p, parts: [] }),
    "Choose at least one thing to post.",
  );
});

test("a tenant's posts show its servers", () => {
  assert.deepEqual(newPost("board", "c", true).parts, ["servers"]);
  assert.equal(partsIn("report", true).length, 1);
});
