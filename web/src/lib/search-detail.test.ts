import { assert, test } from "../modules/observe/lib/testing";
import {
  choose,
  defaultPrefs,
  detailQuery,
  expand,
  keyFieldGroups,
  keyItem,
  parsePrefs,
  rowLines,
  shown,
  shows,
  tierItems,
  tiers,
  toggle,
} from "./search-detail";
import { segments, serverRequest, type SearchTypes } from "./search";

const types: SearchTypes = {
  common: [],
  sources: [],
  types: [
    {
      name: "container",
      label: "Containers",
      icon: "container",
      source: "core",
      fields: [
        { name: "server", kind: "ref", ref: "server" },
        { name: "image", kind: "keyword", label: "Image", key: true },
        { name: "state", kind: "enum" },
      ],
    },
    {
      name: "server",
      label: "Servers",
      icon: "server",
      source: "core",
      fields: [{ name: "kind", kind: "enum", label: "Kind", key: true }],
    },
    {
      name: "group",
      label: "Groups",
      icon: "users",
      source: "core",
      fields: [],
    },
  ],
};
const groups = keyFieldGroups(types);

test("each tier shows the one before and adds to it", () => {
  const want: Record<string, string[]> = {
    minimal: ["name", "type"],
    basic: ["name", "type", "location"],
    standard: ["name", "type", "location", "status"],
    detailed: ["name", "type", "location", "status", "snippet", "tags"],
    full: [
      "name",
      "type",
      "location",
      "status",
      "snippet",
      "tags",
      "keys",
      "description",
      "id",
      "changed",
    ],
  };
  for (const t of tiers) assert.deepEqual([...tierItems(t)], want[t], t);
  // Full shows every key field of every type; Detailed none.
  assert.ok(shows(tierItems("full"), "image", "container"));
  assert.ok(!shows(tierItems("detailed"), "image", "container"));
  // Name always shows.
  assert.ok(shows(new Set(), "name"));
});

test("Minimal is the default and asks Core for the least", () => {
  assert.deepEqual(defaultPrefs.level, "minimal");
  assert.deepEqual(parsePrefs(null), { level: "minimal", items: ["name"] });
  assert.deepEqual(parsePrefs({ level: "huge", items: [1, "tags"] }), {
    level: "minimal",
    items: ["name", "tags"],
  });
  assert.equal(detailQuery(defaultPrefs), "detail=minimal");
  assert.equal(
    serverRequest("all", "web", detailQuery(defaultPrefs)),
    "/search?q=web&detail=minimal",
  );
});

test("key fields come from what Core marks, grouped per type", () => {
  assert.deepEqual(groups, [
    {
      type: "container",
      label: "Containers",
      fields: [{ name: "image", label: "Image" }],
    },
    {
      type: "server",
      label: "Servers",
      fields: [{ name: "kind", label: "Kind" }],
    },
  ]);
});

test("ticking an item from a tier switches to Custom with the tier's items", () => {
  const basic = choose(defaultPrefs, "basic");
  const p = toggle(basic, "tags", groups);
  assert.equal(p.level, "custom");
  assert.deepEqual(p.items, ["name", "type", "location", "tags"]);
  // Unticking from Full keeps every other key field.
  const q = toggle(
    choose(defaultPrefs, "full"),
    keyItem("server", "kind"),
    groups,
  );
  assert.ok(q.items.includes(keyItem("container", "image")));
  assert.ok(!q.items.includes(keyItem("server", "kind")));
  assert.ok(shows(shown(q), "image", "container"));
  assert.ok(!shows(shown(q), "kind", "server"));
  // Name cannot be turned off.
  assert.deepEqual(toggle(p, "name", groups), p);
  assert.ok(shown(toggle(p, "type", groups)).has("name"));
  // Choosing a tier and back keeps the custom ticks.
  assert.deepEqual(choose(choose(p, "full"), "custom"), p);
});

test("Custom asks Core for only what it shows", () => {
  assert.equal(
    detailQuery({ level: "custom", items: ["name", "type", "id"] }),
    "detail=custom",
  );
  assert.equal(
    detailQuery({
      level: "custom",
      items: ["name", "tags", "changed", keyItem("server", "kind")],
    }),
    "detail=custom&fields=tags,changed,keys",
  );
  assert.equal(detailQuery({ level: "full", items: [] }), "detail=full");
});

test("rows of a level are as tall as its lines", () => {
  assert.equal(rowLines(tierItems("minimal")), 1);
  assert.equal(rowLines(tierItems("basic")), 2);
  assert.equal(rowLines(tierItems("standard")), 2);
  assert.equal(rowLines(tierItems("detailed")), 4);
  assert.equal(rowLines(tierItems("full")), 5);
  assert.equal(rowLines(new Set(["name", keyItem("server", "kind")])), 2);
});

test("expand writes a tier out in row order", () => {
  assert.deepEqual(expand(tierItems("full"), groups), [
    "name",
    "type",
    "location",
    "status",
    "snippet",
    "tags",
    "description",
    "id",
    "changed",
    keyItem("container", "image"),
    keyItem("server", "kind"),
  ]);
});

test("matched text is split for bold at Core's offsets", () => {
  // Core folds case and accents: "cafe" matched "Café".
  assert.deepEqual(segments("Café Ops", [[0, 4]]), [
    { text: "Café", mark: true },
    { text: " Ops", mark: false },
  ]);
});
