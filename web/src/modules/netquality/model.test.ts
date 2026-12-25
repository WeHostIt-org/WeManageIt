import { assert, test } from "../observe/lib/testing";
import {
  change,
  comparePaths,
  formProblem,
  heat,
  historyPath,
  isRoute,
  loss,
  ms,
  newGroup,
  routeFrom,
  routeHash,
  traffic,
  type Hop,
} from "./model";

test("the page's link keeps its tab, filters and open link", () => {
  assert.equal(routeHash({ tab: "overview" }), "#observe/network-quality");
  const hash = routeHash({ tab: "links", group: "g 1", state: "down" });
  assert.equal(hash, "#observe/network-quality?tab=links&group=g+1&state=down");
  assert.deepEqual(routeFrom(hash), {
    tab: "links",
    link: "",
    group: "g 1",
    state: "down",
    server: "",
  });
  assert.equal(routeFrom("#observe/slos?tab=links").tab, "overview");
  assert.ok(!isRoute("#observe/network-qualityx"));
});

test("numbers that are not known never read as zero", () => {
  assert.equal(ms(null), "—");
  assert.equal(loss(undefined), "—");
  assert.equal(ms(0.42), "0.42 ms");
  assert.equal(ms(123.4), "123 ms");
  assert.equal(loss(0), "0%");
  assert.equal(loss(2.5), "2.5%");
  assert.equal(traffic(2688), "2.7 kbit/s");
});

test("a change is said in words, and only when both windows are known", () => {
  assert.equal(change(12, 10, ms), "2.00 ms more than before");
  assert.equal(change(1, 3, loss), "2.0% less than before");
  assert.equal(change(5, 5.001, ms), "Same as before");
  assert.equal(change(null, 5, ms), "");
  assert.equal(change(5, null, ms), "");
});

test("a cell is coloured against the group's threshold", () => {
  assert.deepEqual(
    [1, 30, 70, 100, 200].map((v) => heat(v, 100)),
    [0, 1, 2, 3, 4],
  );
  assert.equal(heat(500, 0), 0);
});

test("a hop that did not answer is not a change of path", () => {
  const hop = (ttl: number, address: string): Hop => ({
    ttl,
    address,
    sent: 3,
    received: address ? 3 : 0,
    avgUs: 100,
  });
  assert.deepEqual(
    comparePaths(
      [hop(1, "10.0.0.1"), hop(2, ""), hop(3, "192.0.2.1")],
      [
        hop(1, "10.0.0.1"),
        hop(2, "192.0.2.9"),
        hop(3, "198.51.100.1"),
        hop(4, "192.0.2.1"),
      ],
    ).map((r) => r.change),
    ["same", "silent", "moved", "added"],
  );
});

test("a group form names what is missing", () => {
  assert.equal(formProblem(newGroup), "Enter a name");
  const g = { ...newGroup, name: "Sites" };
  assert.match(formProblem(g), /server or tag/);
  assert.equal(formProblem({ ...g, tags: ["edge"] }), "");
  assert.match(
    formProblem({ ...g, tags: ["edge"], method: "udp", port: 0 }),
    /port/,
  );
  assert.match(formProblem({ ...g, members: ["a"], topology: "hub" }), /hub/);
  assert.match(
    formProblem({ ...g, topology: "custom", pairs: [{ a: "a", b: "a" }] }),
    /two different/,
  );
});

test("a history link asks for whole minutes and the window before", () => {
  const p = historyPath("x", "1h", Date.UTC(2026, 0, 2, 3, 4, 59));
  assert.equal(
    decodeURIComponent(p),
    "/network-quality/links/x/history?from=2026-01-02T02:04:00Z&to=2026-01-02T03:04:00Z&compare=true",
  );
});
