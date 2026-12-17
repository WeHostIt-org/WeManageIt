import { assert, test } from "../observe/lib/testing";
import { parse, slugger } from "../wiki/markdown";
import {
  liveKey,
  liveRefOf,
  liveRefsOf,
  liveSource,
  maxLiveBlocks,
  sparkSummary,
} from "./model";

test("live blocks are read from a page's code blocks", () => {
  assert.deepEqual(liveRefOf("\n  runbook  rb-1 \n"), {
    kind: "runbook",
    ref: "rb-1",
  });
  assert.deepEqual(liveRefOf("runbook"), { kind: "", ref: "" });
  const md = [
    liveSource("asset", "a-1"),
    "> " + liveSource("monitor", "m-1").replace(/\n/g, "\n> "),
    "```go\nasset no\n```",
    liveSource("asset", "a-1"),
  ].join("\n\n");
  const refs = liveRefsOf(parse(md, slugger()));
  assert.deepEqual(refs.map(liveKey), ["asset a-1", "monitor m-1"]);
});

test("a page asks for at most the live blocks Core allows", () => {
  const md = Array.from({ length: maxLiveBlocks + 5 }, (_, i) =>
    liveSource("asset", "a" + i),
  ).join("\n\n");
  assert.equal(liveRefsOf(parse(md, slugger())).length, maxLiveBlocks);
});

test("response times are also said in words", () => {
  assert.equal(sparkSummary([0, 0]), "No response times in the last 24 hours.");
  assert.equal(
    sparkSummary([40, 0, 44]),
    "Response times over the last 24 hours, from 40 to 44 ms; the latest 44 ms.",
  );
});
