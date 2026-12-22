import { assert, test } from "../observe/lib/testing";
import type { Overview } from "./model";
import { verdict } from "./Overview";

const text = (counts: Record<string, number>) =>
  verdict({ counts, attention: [] } as unknown as Overview)?.text;

test("the verdict says how many monitors are up", () => {
  assert.equal(text({ total: 8, up: 8 }), "All 8 monitors are up");
  assert.equal(text({ total: 1, up: 1 }), "1 monitor is up");
  assert.equal(
    text({ total: 8, up: 6, paused: 1, maintenance: 1 }),
    "6 of 8 monitors are up; the rest are paused or in maintenance",
  );
  assert.equal(text({ total: 8, up: 7, down: 1 }), "1 monitor is down");
  assert.equal(text({ total: 0 }), undefined);
});
