import { assert, test } from "../observe/lib/testing";
import {
  applySuggestion,
  basicToWQL,
  byteOffset,
  charIndex,
  inProject,
  listToWQL,
  splitOrder,
} from "./wql";

test("byte offsets and string indexes agree", () => {
  const s = 'summary ~ "café ☕" AND ';
  for (let i = 0; i <= s.length; i++)
    assert.equal(charIndex(s, byteOffset(s, i)), i);
  assert.equal(byteOffset("é", 1), 2);
});

test("a suggestion replaces what is being typed", () => {
  const r = applySuggestion("statu = Done", 0, 5, "status");
  assert.equal(r.text, "status = Done");
  const end = applySuggestion("priority = hi", 11, 13, "high");
  assert.equal(end.text, "priority = high ");
  assert.equal(end.cursor, 16);
});

test("the basic builder writes WQL", () => {
  assert.equal(
    basicToWQL({
      project: "OPS",
      status: "In Progress",
      assignee: "me",
      priority: "",
      text: 'say "hi"',
    }),
    'project = OPS AND statusCategory = "In Progress" AND assignee = currentUser() AND text ~ "say \\"hi\\"" ORDER BY updated DESC',
  );
  assert.equal(
    basicToWQL({
      project: "",
      status: "",
      assignee: "",
      priority: "",
      text: "",
    }),
    " ORDER BY updated DESC",
  );
});

test("a list's query stays in its project", () => {
  assert.equal(
    inProject("OPS", "type = Bug OR flagged = true order  by due"),
    "project = OPS AND (type = Bug OR flagged = true) order  by due",
  );
  assert.equal(inProject("OPS", ""), "project = OPS");
  assert.equal(
    inProject("OPS", "ORDER BY rank"),
    "project = OPS ORDER BY rank",
  );
  assert.deepEqual(splitOrder('summary ~ "order by \\" x" ORDER BY key'), [
    'summary ~ "order by \\" x"',
    "ORDER BY key",
  ]);
});

test("a list's filters are written as WQL", () => {
  assert.equal(
    listToWQL({
      q: "disk full",
      assignee: "me",
      category: "open",
      type: "Bug",
    }),
    'text ~ "disk full" AND type = Bug AND statusCategory != Done AND assignee = currentUser()',
  );
  assert.equal(
    listToWQL({ q: "ops-12", assignee: "none", category: "todo", type: "" }),
    'key = OPS-12 AND statusCategory = "To Do" AND assignee IS EMPTY',
  );
  assert.equal(listToWQL({ q: "", assignee: "", category: "", type: "" }), "");
});
