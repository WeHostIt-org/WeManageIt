import { assert, test } from "../observe/lib/testing";
import { hostSummaryOf } from "./hostSummary";

test("the timeline shows a host run's summary per Server", () => {
  assert.equal(
    hostSummaryOf("5 Succeeded, 1 Failed, 1 Offline"),
    "5 Succeeded, 1 Failed, 1 Offline",
  );
  assert.equal(hostSummaryOf("Waiting for Approval"), "Waiting for Approval");
  assert.equal(
    hostSummaryOf("0 Succeeded, 2 Failed. Not every Server succeeded"),
    "0 Succeeded, 2 Failed. Not every Server succeeded",
  );
  assert.equal(hostSummaryOf("Submitted the current action definition"), "");
  assert.equal(hostSummaryOf(undefined), "");
});
