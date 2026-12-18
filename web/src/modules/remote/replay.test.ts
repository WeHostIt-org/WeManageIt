import { assert, test } from "../observe/lib/testing";
import {
  formatBytes,
  formatTime,
  indexAt,
  markers,
  parseCast,
  plain,
  search,
  size,
} from "./replay";
import { linkedRecording, watchPath } from "./recordings-api";

const cast = [
  JSON.stringify({ version: 2, width: 100, height: 30, title: "edge-02" }),
  JSON.stringify([0, "o", "$ whoami\r\n"]),
  JSON.stringify([0.5, "o", "\x1b[1mroot\x1b[0m\r\n"]),
  "not json",
  JSON.stringify([0.4, "o", "late\r\n"]),
  JSON.stringify([7, "r", "120x40"]),
  JSON.stringify([9, "x", "unknown kind"]),
  JSON.stringify([12, "o", "<img src=x onerror=alert(1)>\r\n"]),
  "",
].join("\n");

test("parseCast keeps good events, in order, and skips the rest", () => {
  const c = parseCast(cast);
  assert.equal(c.header.width, 100);
  assert.equal(c.header.title, "edge-02");
  assert.equal(c.events.length, 5);
  // A time going backwards is held at the last one.
  assert.equal(c.events[2].t, 0.5);
  assert.equal(c.duration, 12);
  // Output stays text: nothing in it is interpreted.
  assert.equal(c.events[4].data, "<img src=x onerror=alert(1)>\r\n");
});

test("parseCast bounds the header and survives a missing one", () => {
  const huge = parseCast(
    JSON.stringify({ version: 2, width: 999999, height: -5 }),
  );
  assert.equal(huge.header.width, 1000);
  assert.equal(huge.header.height, 1);
  const none = parseCast('[1,"o","x"]\n[2,"o","y"]');
  assert.equal(none.header.width, 80);
  assert.equal(none.events.length, 1);
});

test("indexAt counts events at or before a time", () => {
  const { events } = parseCast(cast);
  assert.equal(indexAt(events, -1), 0);
  assert.equal(indexAt(events, 0), 1);
  assert.equal(indexAt(events, 0.5), 3);
  assert.equal(indexAt(events, 100), events.length);
});

test("size reads resize events and refuses others", () => {
  assert.deepEqual(size("120x40"), { cols: 120, rows: 40 });
  assert.equal(size("120x"), null);
  assert.equal(size("1x1;rm"), null);
});

test("search finds plain text with its time", () => {
  const { events } = parseCast(cast);
  const found = search(events, "ROOT");
  assert.equal(found.length, 1);
  assert.equal(found[0].text, "root");
  assert.equal(found[0].t, 0.5);
  assert.equal(search(events, "  ").length, 0);
  assert.equal(plain("\x1b]0;title\x07a\x1b[31mb\x1b[0m\x07"), "ab");
});

test("search stays within its limit on long recordings", () => {
  const events = Array.from({ length: 5000 }, (_, i) => ({
    t: i,
    kind: "o" as const,
    data: "match\r\n",
  }));
  assert.equal(search(events, "match", 200).length, 200);
});

test("markers note resizes and pauses", () => {
  const { events } = parseCast(cast);
  const m = markers(events);
  assert.deepEqual(
    m.map((x) => x.label),
    ["Resized to 120×40", "After a 0:11 pause"],
  );
});

test("formatTime and formatBytes", () => {
  assert.equal(formatTime(0), "0:00");
  assert.equal(formatTime(75.9), "1:15");
  assert.equal(formatTime(3725), "1:02:05");
  assert.equal(formatBytes(512), "512 B");
  assert.equal(formatBytes(1536), "1.5 KB");
  assert.equal(formatBytes(5 * 1024 * 1024), "5.0 MB");
});

test("linkedRecording accepts only an ID", () => {
  const id = "0a1b2c3d-0000-4000-8000-00000000abcd";
  assert.equal(linkedRecording("#Session%20recordings?recording=" + id), id);
  assert.equal(
    linkedRecording("#Session%20recordings?recording=../../api/x"),
    "",
  );
  assert.equal(linkedRecording("#Session%20recordings"), "");
  assert.equal(watchPath(id), `/api/remote/sessions/${id}/watch`);
  assert.equal(
    watchPath("a/b"),
    "/api/remote/sessions/" + encodeURIComponent("a/b") + "/watch",
  );
});

test("a typist marker becomes a place to jump to", () => {
  const { events } = parseCast(
    [
      JSON.stringify({ version: 2, width: 80, height: 24 }),
      JSON.stringify([1, "o", "$ "]),
      JSON.stringify([2, "m", "Typed by \u001b[31mexample\u0007"]),
      JSON.stringify([3, "x", "ignored"]),
    ].join("\n"),
  );
  assert.equal(events.length, 2);
  assert.deepEqual(markers(events), [{ t: 2, label: "Typed by example" }]);
});
