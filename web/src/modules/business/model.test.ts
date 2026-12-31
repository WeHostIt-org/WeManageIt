import { assert, test } from "../observe/lib/testing";
import {
  below,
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
