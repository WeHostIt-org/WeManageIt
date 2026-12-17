import { assert, test } from "../observe/lib/testing";
import {
  cleanTag,
  fileSize,
  linkTarget,
  resolvePath,
  snippetParts,
  tagSearchLink,
} from "./model";
import { reviewState } from "./Linking";

test("snippet marks split into matched and plain text", () => {
  assert.deepEqual(snippetParts("the \u0002firewall\u0003 rules"), [
    { text: "the ", match: false },
    { text: "firewall", match: true },
    { text: " rules", match: false },
  ]);
  // Markup in page text stays text: nothing is parsed as HTML.
  assert.deepEqual(snippetParts("<b>x</b>"), [
    { text: "<b>x</b>", match: false },
  ]);
  assert.deepEqual(snippetParts(""), []);
});

test("tags are cleaned as the server keeps them", () => {
  assert.equal(cleanTag(" On Call "), "on-call");
  assert.equal(cleanTag("DNS_zone"), "dns-zone");
  assert.equal(cleanTag("<script>"), "script");
  assert.equal(cleanTag("--"), "");
});

test("file links download and API links are blocked", () => {
  const id = "/api/docs/attachments/0b5c6a0e-1d2f-4a3b-8c9d-0e1f2a3b4c5d";
  assert.deepEqual(linkTarget(id, "a/b"), { kind: "file", href: id });
  assert.deepEqual(linkTarget(id + "?original=1", "a/b"), {
    kind: "file",
    href: id,
  });
  assert.deepEqual(linkTarget("/api/docs/pages/x/export", "a"), {
    kind: "blocked",
  });
});

test("relative links resolve as the server's link index does", () => {
  // The same cases as resolveRel in internal/modules/docs/dw2_test.go.
  assert.equal(resolvePath("a/b/c", "x"), "a/b/x");
  assert.equal(resolvePath("a/b/c", "./x"), "a/b/c/x");
  assert.equal(resolvePath("a/b/c", "../x"), "a/x");
  assert.equal(resolvePath("a/b/c", "/x/y"), "x/y");
  assert.equal(resolvePath("a", "x.md"), "x");
  assert.equal(resolvePath("a", "../../x"), null);
});

test("review dates and sizes read in words", () => {
  const today = new Date("2027-03-10T12:00:00Z");
  assert.equal(reviewState("2027-03-01", today), "overdue");
  assert.equal(reviewState("2027-03-10", today), "due");
  assert.equal(reviewState(undefined, today), "");
  assert.equal(fileSize(512), "512 B");
  assert.equal(fileSize(2048), "2 KB");
  assert.equal(fileSize(3 * 1024 * 1024), "3.0 MB");
});

test("a tag links to Docs Search for its space", () => {
  assert.equal(
    tagSearchLink("on-call", "abc"),
    "#Docs%20search?tags=on-call&space=abc",
  );
  assert.equal(tagSearchLink("a&b"), "#Docs%20search?tags=a%26b");
});
