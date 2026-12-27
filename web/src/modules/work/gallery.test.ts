import { assert, test } from "../observe/lib/testing";
import type { ProjectTemplate } from "./model";
import { findTemplates, groupsOf, keyFor } from "./gallery";

const template = (name: string, group: string, type: string) =>
  ({
    id: name,
    name,
    group,
    description: "",
    issueTypes: [{ name: type, icon: "bug" }],
  }) as unknown as ProjectTemplate;
const list = [
  template("Scrum", "Software", "Story"),
  template("Bug Tracking", "Software", "Bug"),
  template("Sales Pipeline", "Business", "Deal"),
];

test("templates are found by group and by every word", () => {
  assert.deepEqual(groupsOf(list), ["Software", "Business"]);
  const names = (group: string, words: string) =>
    findTemplates(list, group, words).map((t) => t.name);
  assert.deepEqual(names("", ""), ["Scrum", "Bug Tracking", "Sales Pipeline"]);
  assert.deepEqual(names("Software", "bug"), ["Bug Tracking"]);
  assert.deepEqual(names("", "DEAL sales"), ["Sales Pipeline"]);
  assert.deepEqual(names("Business", "bug"), []);
});

test("a key comes from the project's name", () => {
  assert.equal(keyFor("Operations"), "OPERAT");
  assert.equal(keyFor("Service Desk"), "SD");
  assert.equal(keyFor("  Café 2 Go! "), "C2G");
  assert.equal(keyFor("2024 Plan"), "P");
  assert.equal(keyFor(""), "");
});
