import { assert, test } from "../observe/lib/testing";
import { commitWords, stateWords, type MoveItem } from "./move";

const item = (over: Partial<MoveItem>): MoveItem => ({
  kind: "stack",
  id: "s",
  name: "blog",
  from: "a",
  fromName: "compose-imported",
  state: "ready",
  runDirectory: "",
  sameRemote: false,
  keepsCommit: false,
  needsDeploy: false,
  ...over,
});

test("a move preview row says whether it matches, needs changes or cannot move", () => {
  assert.equal(stateWords(item({})).text, "Matches");
  assert.equal(stateWords(item({ state: "adjust" })).text, "Needs Changes");
  assert.equal(stateWords(item({ state: "blocked" })).text, "Cannot Move");
  assert.equal(stateWords(item({ state: "failed" })).tone, "bad");
});

test("a moved Stack keeps its commit or needs a deploy", () => {
  assert.equal(
    commitWords(item({ keepsCommit: true })),
    "Keeps its deployed commit",
  );
  assert.equal(
    commitWords(item({ needsDeploy: true })),
    "Will show as needing a deploy",
  );
  assert.equal(commitWords(item({ kind: "checkout", keepsCommit: true })), "");
  assert.equal(commitWords(item({ state: "blocked", keepsCommit: true })), "");
});
