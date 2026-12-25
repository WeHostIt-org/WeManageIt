import assert from "node:assert/strict";
import { test } from "../observe/lib/testing";
import { stillAcknowledged } from "./composeNotice";

test("an acknowledged Compose file notice comes back after seven days", () => {
  const now = Date.UTC(2026, 0, 20),
    day = 86400000;
  assert.ok(!stillAcknowledged(0, now));
  assert.ok(stillAcknowledged(now, now));
  assert.ok(stillAcknowledged(now - 7 * day + 1, now));
  assert.ok(!stillAcknowledged(now - 7 * day, now));
  // A clock that was ahead does not hide it for longer.
  assert.ok(!stillAcknowledged(now + day, now));
});
