import { assert, test } from "../observe/lib/testing";
import {
  addDays,
  between,
  documentState,
  forText,
  hoursText,
  minutesOf,
  mondayOf,
  onDay,
  weekday,
  type Leave,
} from "./staff";

test("days are counted without a time zone", () => {
  assert.equal(addDays("2027-02-28", 1), "2027-03-01");
  assert.equal(mondayOf("2027-01-03"), "2026-12-28");
  assert.equal(mondayOf("2026-12-28"), "2026-12-28");
  assert.equal(weekday("2027-01-03"), 7);
  assert.equal(between("2026-12-31", "2027-03-01"), 60);
});

test("hours are read as people type them", () => {
  assert.deepEqual(
    ["1.5", "1,5", "1:30", " 8 "].map(minutesOf),
    [90, 90, 90, 480],
  );
  assert.deepEqual(
    ["", "abc", "-1", "1:75", "0"].map(minutesOf),
    [0, 0, 0, 0, 0],
  );
  assert.equal(hoursText(450), "7.5");
});

test("a document says what it needs", () => {
  const d = { endsOn: "", signing: false, signedAt: null },
    now = "2026-12-31",
    tone = (endsOn: string) => documentState({ ...d, endsOn }, now)[0];
  assert.deepEqual(documentState(d, now), ["neutral", "No End"]);
  assert.equal(
    documentState({ ...d, signing: true }, now)[1],
    "Waiting for a Signature",
  );
  assert.equal(tone("2026-12-30"), "bad");
  assert.equal(tone("2026-12-31"), "warn");
  assert.equal(tone("2028-01-01"), "good");
});

test("approved leave shows before a request on the same day", () => {
  const one = (id: string, state: string) =>
    ({
      id,
      state,
      personId: "p",
      from: "2027-01-04",
      until: "2027-01-06",
    }) as Leave;
  const list = [one("a", "asked"), one("b", "approved")];
  assert.equal(onDay(list, "p", "2027-01-06")?.id, "b");
  assert.equal(onDay(list, "p", "2027-01-07"), undefined);
  assert.equal(onDay(list, "q", "2027-01-05"), undefined);
});

test("a policy says whom it is for", () => {
  assert.equal(forText({ team: "", location: "" }), "Everyone");
  assert.equal(
    forText({ team: "Support", location: "Toronto" }),
    "Support, Toronto",
  );
  assert.equal(forText({ team: "", location: "Toronto" }), "Toronto");
});
