import { assert, test } from "../observe/lib/testing";
import {
  applies,
  counter,
  fieldTokens,
  insertAt,
  pieces,
  previewTypeFilter,
  typeRows,
  usedBy,
  type Template,
} from "./templatesModel";

function tpl(
  eventType: string,
  format: Template["format"],
  id = eventType + format,
): Template {
  return {
    id,
    eventType,
    format,
    subject: "",
    body: "x",
    version: 1,
    updatedAt: "",
    deletedAt: null,
  };
}

test("event types group their formats in tab order", () => {
  const rows = typeRows(
    [
      tpl("gitlab.pipeline.failed", "html"),
      tpl("alert.*", "discord"),
      tpl("gitlab.pipeline.failed", "text"),
    ],
    ["new.type"],
  );
  assert.deepEqual(
    rows.map((r) => [r.eventType, r.formats.join()]),
    [
      ["alert.*", "discord"],
      ["gitlab.pipeline.failed", "text,html"],
      ["new.type", ""],
    ],
  );
});

test("counters follow each provider's limit", () => {
  assert.equal(counter("text", 72, 1), "72 characters · 1 SMS segment");
  assert.equal(counter("text", 400, 3), "400 characters · 3 SMS segments");
  assert.equal(counter("discord", 128, 1), "128 characters of Discord's 2000");
  assert.equal(counter("html", 9, 1), "9 characters");
});

test("usedBy names the Channels of a format", () => {
  const uses = [
    {
      format: "discord" as const,
      channels: [{ id: "1", name: "#ci", kind: "discord", enabled: true }],
    },
  ];
  assert.equal(
    usedBy("discord", uses),
    "Discord Channels use this format: #ci.",
  );
  assert.equal(
    usedBy("slack", uses),
    "Slack Channels use this format: none yet.",
  );
});

test("applies says where the text comes from", () => {
  const list = [tpl("alert.*", "text", "t1")];
  assert.equal(
    applies({ source: "template", templateId: "t1" }, list, false),
    "The alert.* Text template",
  );
  assert.equal(
    applies({ source: "standard" }, list, false),
    "The standard text, as today",
  );
  assert.equal(applies({ source: "input" }, list, true), "Your edits");
  assert.equal(applies({ source: "input" }, list, false), "This template");
});

test("fields that are not identifiers are read with index", () => {
  assert.deepEqual(fieldTokens({ ref: "main", "Run Time": "6m" }), [
    ".title",
    ".body",
    ".severity",
    ".link",
    'index .fields "Run Time"',
    ".fields.ref",
  ]);
});

test("insertAt replaces the selection and moves the caret", () => {
  assert.deepEqual(insertAt("Hi !", 3, 3, ".title"), {
    text: "Hi {{.title}}!",
    caret: 13,
  });
  assert.deepEqual(insertAt("abc", 0, 3, ".x"), { text: "{{.x}}", caret: 6 });
});

test("pieces reads bold and http links only", () => {
  assert.deepEqual(
    pieces("By **Kyle** [Open](https://x.test/a) [bad](javascript:alert(1))"),
    [
      { kind: "text", text: "By " },
      { kind: "bold", text: "Kyle" },
      { kind: "text", text: " " },
      { kind: "link", text: "Open", href: "https://x.test/a" },
      { kind: "text", text: " [bad](javascript:alert(1))" },
    ],
  );
});

test("preview events filter by type or prefix glob", () => {
  assert.equal(
    previewTypeFilter("gitlab.pipeline.failed"),
    "gitlab.pipeline.failed",
  );
  assert.equal(previewTypeFilter("gitlab.*"), "gitlab.*");
  assert.equal(previewTypeFilter("*"), "");
  assert.equal(previewTypeFilter("*.failed"), "");
});
