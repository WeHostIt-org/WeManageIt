import assert from "node:assert/strict";
import { test } from "../modules/observe/lib/testing";
import { filterMap } from "./navmap";

const page = (title: string, words: string[] = []) => ({
  key: title,
  title,
  words,
});
const groups = [
  {
    key: "infrastructure",
    title: "Infrastructure",
    pages: [page("Containers", ["docker"]), page("Databases", ["postgres"])],
  },
  { key: "observe", title: "Observe", pages: [page("Logs"), page("Traces")] },
];
const found = (filter: string) =>
  filterMap(groups, filter).map(
    (g) => g.title + ": " + g.pages.map((p) => p.title).join(", "),
  );

test("the sidebar map's filter finds pages by name, keyword and workspace", () => {
  assert.equal(filterMap(groups, "  "), groups);
  assert.deepEqual(found("log"), ["Observe: Logs"]);
  assert.deepEqual(found("POSTGRES"), ["Infrastructure: Databases"]);
  assert.deepEqual(found("observe"), ["Observe: Logs, Traces"]);
  assert.deepEqual(found("infra dock"), ["Infrastructure: Containers"]);
  assert.deepEqual(found("nothing here"), []);
});
