import { assert, test } from "../observe/lib/testing";
import { addressOf, framed, pageAt } from "./frames";

const address = "https://live.example.org/base",
  here = { hostname: "manage.example.org", protocol: "https:" };

test("a frame shows only pages of the connection's own address", () => {
  assert.equal(
    pageAt(address, "/o/a/room?embed=1"),
    "https://live.example.org/o/a/room?embed=1",
  );
  for (const path of [
    "https://evil.example/",
    "//evil.example/",
    "/\\evil.example/",
    "\\\\evil.example",
    "/\t/evil.example/",
    "javascript:alert(1)",
    "room",
    "",
    undefined,
    { toString: () => "/x" },
  ])
    assert.equal(pageAt(address, path), "", String(path));
  assert.equal(pageAt("javascript:alert(1)", "/x"), "");
  assert.equal(pageAt("not an address", "/x"), "");
});

test("a frame that cannot be shown says why and keeps the way out", () => {
  assert.deepEqual(framed(address, { page: "/room" }, here), {
    page: "https://live.example.org/room",
    open: "https://live.example.org/room",
    note: "",
  });
  assert.deepEqual(
    framed(address, { note: "Turned off there.", open: "/room" }, here),
    {
      page: "",
      open: "https://live.example.org/room",
      note: "Turned off there.",
    },
  );
  for (const at of [
    "https://manage.example.org:8443",
    "https://MANAGE.example.org.",
    "http://live.example.org",
  ]) {
    const shown = framed(at, { page: "/room" }, here);
    assert.equal(shown.page, "", at);
    assert.match(shown.note, /its own tab/);
    assert.notEqual(shown.open, "");
  }
  assert.equal(framed(undefined, { page: "/room" }, here).page, "");
  assert.equal(framed(address, null, here).page, "");
});

test("a frame uses the address of the connection that answered", () => {
  const all = {
    main: { url: "https://stream.example.com" },
    test: { url: "https://stream.test.example.com" },
  };
  const answer = { page: "/o/relay/e/wr27/control-room" },
    here = { hostname: "manage.example.com", protocol: "https:" };
  // The page shows main; the opened row is of the other connection.
  assert.equal(
    framed(addressOf(all, "test", "url"), answer, here).page,
    "https://stream.test.example.com/o/relay/e/wr27/control-room",
  );
  // A connection that is not known has no address, not the first one's.
  assert.equal(framed(addressOf(all, "gone", "url"), answer, here).page, "");
  assert.equal(framed(addressOf(all, "gone", "url"), answer, here).open, "");
});
