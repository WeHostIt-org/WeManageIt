import { assert, test } from "../observe/lib/testing";
import { docLinkValid } from "./planModel";
import {
  gapTone,
  metText,
  percent,
  quarterOf,
  recentQuarters,
  reportFile,
  reportsLink,
} from "./reportModel";

test("quarters are named in UTC and listed newest first", () => {
  assert.equal(quarterOf(new Date("2026-12-31T23:00:00Z")), "2026-Q4");
  assert.equal(quarterOf(new Date("2027-01-01T00:00:00Z")), "2027-Q1");
  assert.deepEqual(recentQuarters(new Date("2026-02-01T00:00:00Z"), 3), [
    "2026-Q1",
    "2025-Q4",
    "2025-Q3",
  ]);
});

test("report links and files name the quarter", () => {
  assert.equal(reportsLink("2026-Q4"), "#Recovery%20reports?quarter=2026-Q4");
  assert.equal(
    reportFile("2026-Q4", "pdf"),
    "/api/recovery/reports/quarter?quarter=2026-Q4&format=pdf",
  );
});

test("gaps and results read plainly", () => {
  assert.equal(gapTone("over-rpo"), "bad");
  assert.equal(gapTone("not-drilled"), "warn");
  assert.equal(metText(null), "Not Judged");
  assert.equal(percent(1, 3), "33%");
  assert.equal(percent(0, 0), "-");
});

test("documentation links are Docs pages or https pages", () => {
  assert.ok(docLinkValid("#docs/ops/recovery/shop.md"));
  assert.ok(docLinkValid("https://wiki.example.com/shop"));
  assert.ok(!docLinkValid("http://wiki.example.com/shop"));
  assert.ok(!docLinkValid("javascript:alert(1)"));
});
