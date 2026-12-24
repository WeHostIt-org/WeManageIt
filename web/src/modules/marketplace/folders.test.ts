import { assert, test } from "../observe/lib/testing";
import { grants } from "./grants";
import { contributionLabels, folders, type Manifest } from "./types";

const base = {
  id: "example.mail",
  name: "Example Mail",
  version: "1.0.0",
  publisher: "Example",
  summary: "Mailboxes.",
  category: "email",
  license: "MIT",
  api: 20,
  egress: [],
  handlers: {},
};
const plugin = (connection?: unknown) =>
  ({ ...base, connection }) as unknown as Manifest;
const folder = {
  id: "dynamic",
  label: "Dynamic Configuration",
  server: "server",
  path: "directory",
  extensions: ["yml"],
};

test("a plugin without folders shows and asks for none", () => {
  for (const connection of [
    undefined,
    null,
    { fields: null },
    { fields: [], folders: null },
    { fields: [], folders: [] },
  ]) {
    const m = plugin(connection);
    assert.deepEqual(folders(m), []);
    assert.deepEqual(contributionLabels(m), []);
    assert.deepEqual(grants(m), []);
  }
});

test("a plugin's folders show and ask for consent", () => {
  const m = plugin({ fields: [], folders: [folder] });
  assert.equal(contributionLabels(m).length, 1);
  assert.deepEqual(grants(m), [
    "folder:dynamic:folder at=server/directory names=yml",
  ]);
});
