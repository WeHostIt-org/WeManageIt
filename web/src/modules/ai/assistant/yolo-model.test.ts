import { assert, test } from "../../observe/lib/testing";
import {
  clock,
  lasted,
  lengthLabel,
  phraseOk,
  runsUnasked,
  secondsLeft,
  stillAsks,
  type Yolo,
} from "./yolo-model";

const y = (x: Partial<Yolo>) => x as Yolo;

test("the time left and how long it lasted", () => {
  assert.equal(clock(3588), "59:48");
  assert.equal(clock(14400), "4:00:00");
  assert.equal(clock(5), "00:05");
  const at = Date.parse("2026-12-28T10:00:00Z");
  assert.equal(secondsLeft(y({ expiresAt: "2026-12-28T10:01:00Z" }), at), 60);
  assert.equal(secondsLeft(y({ expiresAt: "2026-12-28T09:00:00Z" }), at), 0);
  const ended = y({
    startedAt: "2026-12-28T10:00:00Z",
    endedAt: "2026-12-28T10:12:10Z",
  });
  assert.equal(lasted(ended), "12 min");
  assert.deepEqual([15, 60, 240].map(lengthLabel), [
    "15 Minutes",
    "1 Hour",
    "4 Hours",
  ]);
});

test("the phrase in any case, and nothing else", () => {
  assert.ok(phraseOk(" yolo  mode "));
  assert.ok(!phraseOk("yolo"));
});

test("step 1 promises only what the policy lets run", () => {
  const strict = { runScripts: false, runProduction: false };
  assert.doesNotMatch(runsUnasked(strict).join(), /Scripts/);
  assert.match(stillAsks(strict).join(), /Running or saving Scripts/);
  assert.match(stillAsks(strict).join(), /production/);
  const loose = { runScripts: true, runProduction: true };
  assert.match(runsUnasked(loose).join(), /saved Scripts and Flows/);
  assert.match(stillAsks(loose).join(), /Deleting/);
  assert.doesNotMatch(stillAsks(loose).join(), /production/);
});
