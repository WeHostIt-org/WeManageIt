import { assert, test } from "../observe/lib/testing";
import { applySuggestion, basicToWQL, byteOffset, charIndex } from "./wql";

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
