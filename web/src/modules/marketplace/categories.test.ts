import { assert, test } from "../observe/lib/testing";
import {
  categoryLabel,
  kindOf,
  railGroups,
  shelfOf,
  type Category,
  type Manifest,
} from "./types";

// A slice of Core's list (pluginkit.CategoryList), in its order.
const cats: Category[] = [
  { id: "cloud", label: "Cloud", definition: "c", group: "Infrastructure" },
  {
    id: "dns",
    label: "DNS & Networking",
    definition: "d",
    group: "Infrastructure",
  },
  { id: "security", label: "Security", definition: "s", group: "Security" },
  { id: "identity", label: "Identity", definition: "i", group: "Security" },
  {
    id: "access",
    label: "Identity",
    definition: "a",
    group: "Security",
    deprecated: true,
    replacement: "identity",
  },
  {
    id: "marketing",
    label: "Marketing",
    definition: "m",
    group: "Business and Data",
  },
  { id: "other", label: "Other", definition: "o", group: "" },
];

test("deprecated and unknown categories are shelved elsewhere", () => {
  assert.equal(shelfOf("access", cats), "identity");
  assert.equal(shelfOf("games", cats), "other");
  assert.equal(shelfOf("cloud", cats), "cloud");
  assert.equal(categoryLabel("access", cats), "Identity");
  assert.equal(categoryLabel("games", cats), "Other");
});

test("the rail groups categories with plugins under their headings", () => {
  const groups = railGroups(
    ["cloud", "cloud", "access", "identity", "marketing"],
    cats,
  );
  assert.deepEqual(
    groups.map((g) => [
      g.heading,
      g.items.map((i) => `${i.category.id}:${i.count}`),
    ]),
    [
      ["Infrastructure", ["cloud:2"]],
      ["Security", ["identity:2"]],
      ["Business and Data", ["marketing:1"]],
    ],
  );
  // Other comes last, alone, only with plugins (an unknown one counts).
  const withOther = railGroups(["games", "dns", "other"], cats);
  assert.deepEqual(withOther.at(-1), {
    heading: "",
    items: [{ category: cats.at(-1)!, count: 2 }],
  });
  assert.equal(railGroups([], cats).length, 0);
});

test("a plugin has a page, only Flow nodes, or neither", () => {
  const m = (x: Partial<Manifest>) => x as Manifest;
  assert.equal(kindOf(m({ page: { title: "A", tabs: [] } } as never)), "page");
  assert.equal(kindOf(m({ nodes: [{ id: "n", title: "N" }] })), "nodes");
  assert.equal(kindOf(m({ nodes: [] })), "");
});
