import { assert, test } from "../observe/lib/testing";
import {
  below,
  cents,
  money,
  mood,
  timeline,
  why,
  worth,
  wqlText,
  matches,
  orgTree,
  pageHash,
  queryIn,
  type Person,
} from "./model";

const person = (id: string, managerId = "", more: Partial<Person> = {}) =>
  ({
    id,
    name: id,
    title: "",
    team: "",
    location: "",
    email: "",
    account: "",
    managerId,
    state: "working",
    ...more,
  }) as Person;

test("the org chart leaves out people who left, not those below them", () => {
  const tree = orgTree([
    person("alone"),
    person("alex"),
    person("dana", "alex"),
    person("sam", "dana"),
    person("gone", "alex", { state: "left" }),
    person("lee", "gone"),
  ]);
  assert.deepEqual(
    tree.map((b) => b.person.id),
    ["alex", "alone", "lee"],
  );
  assert.equal(tree[0].reports[0].reports[0].person.id, "sam");
  assert.equal(tree[0].reports.length, 1);
});

test("nobody below a person can be their manager", () => {
  const people = [
    person("sam", "dana"),
    person("dana", "alex"),
    person("alex"),
    person("ben"),
  ];
  assert.deepEqual([...below(people, "alex")].sort(), ["alex", "dana", "sam"]);
  assert.deepEqual([...below(people, "sam")], ["sam"]);
});

test("a search needs every word, in any field", () => {
  const p = person("Sam Okafor", "", { team: "Infrastructure" });
  assert.ok(matches(p, ""));
  assert.ok(matches(p, "infra sam"));
  assert.ok(!matches(p, "sam support"));
});

test("a page reads only its own address", () => {
  const hash = pageHash("companies", { company: "a b", q: "" });
  assert.equal(hash, "#Business%20companies?company=a+b");
  assert.equal(queryIn(hash, "companies").get("company"), "a b");
  assert.equal(queryIn(hash, "directory").get("company"), null);
});

test("deals add up exactly, and a year counts for twelve months", () => {
  assert.equal(cents("1200.5"), 120050n);
  assert.deepEqual(
    worth([
      { value: "0.10", per: "month" },
      { value: "0.20", per: "month" },
      { value: "6000.00", per: "year" },
      { value: "3500.50", per: "once" },
    ]),
    { monthly: 50030n, once: 350050n },
  );
  assert.equal(money(50000n, "USD").replace(/^US/, ""), "$500");
});

test("a score says what it means and what it was made from", () => {
  assert.deepEqual(
    [null, 59, 60, 80].map((s) => mood(s)[1]),
    ["Not Scored Yet", "At Risk", "Watch", "Healthy"],
  );
  const part = { measured: true, points: 0, most: 20, value: 0, count: 5 };
  assert.equal(why({ ...part, part: "requests" }), "5 open");
  assert.equal(
    why({ ...part, part: "requests", measured: false }),
    "Nothing measured yet",
  );
});

test("a timeline is newest first, whatever the time is written like", () => {
  const list = timeline(
    [
      {
        id: "a",
        kind: "call",
        contactId: "",
        contact: "Maria",
        body: "",
        at: "2026-12-30T12:00:00.5Z",
        by: "dana",
        revision: 1,
      },
    ],
    [],
    [
      {
        number: 7,
        title: "Down",
        severity: 1,
        state: "open",
        triggeredAt: "2026-12-30T12:00:00Z",
        resolvedAt: null,
      },
    ],
  );
  assert.deepEqual(
    list.map((e) => e.title),
    ["Call with Maria", "Incident"],
  );
  assert.equal(wqlText('a "b"'), '"a \\"b\\""');
});
