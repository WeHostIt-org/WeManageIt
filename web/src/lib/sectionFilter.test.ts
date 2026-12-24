import { assert, test } from "../modules/observe/lib/testing";
import { filterSections } from "./sectionFilter";

const list = [
  {
    key: "auto",
    title: "Automation",
    pages: [
      { key: "auto/flows", title: "Flows" },
      { key: "auto/settings", title: "Settings" },
    ],
  },
  {
    key: "ai",
    title: "Artificial Intelligence",
    pages: [{ key: "ai/settings", title: "Settings" }],
  },
];
const keys = (l: typeof list) =>
  l.map((e) => e.key + ":" + e.pages.map((p) => p.key).join(",")).join(" ");

test("a page is found by its name, its workspace or both", () => {
  assert(keys(filterSections(list, "flows")) === "auto:auto/flows");
  assert(
    keys(filterSections(list, "AUTOMATION")) ===
      "auto:auto/flows,auto/settings",
  );
  assert(keys(filterSections(list, "settings auto")) === "auto:auto/settings");
  assert(filterSections(list, "nothing").length === 0);
  assert(keys(filterSections(list, "")) === keys(list));
});

test("one workspace, and only rows with something set", () => {
  assert(keys(filterSections(list, "settings", "ai")) === "ai:ai/settings");
  assert(
    keys(filterSections(list, "", "", (k) => k === "auto/flows")) ===
      "auto:auto/flows",
  );
  assert(keys(filterSections(list, "", "", (k) => k === "ai")) === "ai:");
});
