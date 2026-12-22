import { assert, test } from "../observe/lib/testing";
import { cvss } from "./score";

test("a CVSS score shows one decimal", () => {
  assert.equal(cvss(7), "CVSS 7.0");
  assert.equal(cvss(9.800000190734863), "CVSS 9.8");
});
