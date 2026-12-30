import { assert, test } from "../modules/observe/lib/testing";
import { costText } from "./cost";

test("a request's cost keeps the digits that matter", () => {
  assert.equal(costText(undefined), "");
  assert.equal(costText(0), "$0.00");
  assert.equal(costText(0.00004), "under $0.0001");
  assert.equal(costText(0.0123), "$0.0123");
  assert.equal(costText(1.239), "$1.24");
});
