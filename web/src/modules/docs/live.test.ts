import { assert, test } from "../observe/lib/testing";
import fixtures from "./live-blocks.json";
import {
  liveBlockOf,
  liveBlocksOf,
  liveKey,
  liveRefsOf,
  liveSource,
  maxLiveBlocks,
  sparkSummary,
} from "./model";

test("live blocks are what Core reads, from the shared fixtures", () => {
  assert.ok(fixtures.length >= 20);
  for (const c of fixtures)
    assert.deepEqual(
      liveBlocksOf(c.body).map((r) => [r.kind, r.ref]),
      c.blocks,
      c.name,
    );
});

test("a block is live only when it is a kind and an ID", () => {
  assert.deepEqual(liveBlockOf("live", "runbook rb-1\n"), {
    kind: "runbook",
    ref: "rb-1",
  });
  assert.equal(liveBlockOf("live", "live migration of db-01"), null);
  assert.equal(liveBlockOf("LIVE", "asset a"), null);
  assert.equal(liveBlockOf("go", "asset a"), null);
});

test("a page asks for each block once, at most the live blocks Core allows", () => {
  const md = [
    liveSource("asset", "a-1"),
    "> " + liveSource("monitor", "m-1").replace(/\n/g, "\n> "),
    "```go\nasset no\n```",
    liveSource("asset", "a-1"),
  ].join("\n\n");
  assert.deepEqual(liveRefsOf(md).map(liveKey), ["asset a-1"]);
  const many = Array.from({ length: maxLiveBlocks + 5 }, (_, i) =>
    liveSource("asset", "a" + i),
  ).join("\n\n");
  assert.equal(liveRefsOf(many).length, maxLiveBlocks);
});
test("response times are also said in words", () => {
  assert.equal(sparkSummary([0, 0]), "No response times in the last 24 hours.");
  assert.equal(
    sparkSummary([40, 0, 44]),
    "Response times over the last 24 hours, from 40 to 44 ms; the latest 44 ms.",
  );
});
