import { assert, test } from "../modules/observe/lib/testing";
import { fitStep, fitSteps, fitTokens } from "./headerFit";

test("a step is every step up to it", () => {
  assert.equal(fitTokens(0), "");
  assert.equal(fitTokens(1), "1");
  assert.equal(fitTokens(4), "1 2 3 4");
});

// room: the row fits from step `from` on; applied records each step tried.
function room(from: number) {
  const applied: number[] = [];
  return {
    applied,
    fits: (step: number) => {
      applied.push(step);
      return step >= from;
    },
  };
}

test("a narrower bar goes up to the first step that fits", () => {
  const r = room(5);
  assert.equal(fitStep(2, r.fits), 5);
  // It ends on the step it chose.
  assert.equal(r.applied[r.applied.length - 1], 5);
});

test("a wider bar comes back down while the step below fits", () => {
  const r = room(1);
  assert.equal(fitStep(6, r.fits), 1);
  assert.equal(r.applied[r.applied.length - 1], 1);
  assert.equal(fitStep(3, room(0).fits), 0);
});

test("with an item in use it does not try the steps below", () => {
  const r = room(1);
  assert.equal(fitStep(6, r.fits, false), 6);
  assert.ok(r.applied.every((s) => s >= 6));
});

test("when nothing fits the row may wrap, the last step", () => {
  const r = room(99);
  assert.equal(fitStep(0, r.fits), fitSteps);
  assert.equal(r.applied[r.applied.length - 1], fitSteps);
  // Out-of-range steps are clamped.
  assert.equal(fitStep(-3, room(0).fits), 0);
  assert.equal(fitStep(50, room(0).fits), 0);
});
