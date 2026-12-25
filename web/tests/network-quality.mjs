// Network Quality in a real browser against the built app, with Core's API
// mocked: the matrix, links, map, a link with its history and paths, the
// group form with its preview, servers, and small screens.
//
//   node tests/network-quality.mjs [dist]
import assert from "node:assert/strict";
import { mockApp, servers } from "./mock-app.mjs";

const at = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const nodes = [
  ...servers.map((s) => ({ id: s.id, name: s.name, external: false })),
  { id: "target:gateway", name: "gateway.example.com", external: true },
];
const links = [];
nodes.forEach((a, i) =>
  nodes.forEach((b, j) => {
    if (a === b || a.external) return;
    const bad = i === 0 && j === 2,
      down = i === 1 && j === 3;
    links.push({
      id: `l${i}${j}`,
      groupId: "g1",
      group: "Sites",
      sourceId: a.id,
      source: a.name,
      targetId: b.external ? "" : b.id,
      target: b.name,
      address: b.external ? b.name : `10.0.${j}.4`,
      method: "icmp",
      port: 0,
      intervalSeconds: 15,
      count: 5,
      state: down ? "down" : bad ? "degraded" : "ok",
      since: at(90),
      problem: "",
      error: down ? "No answer" : "",
      lastAt: at(0.2),
      p50Ms: down ? null : bad ? 88 : 4 + i + j,
      p95Ms: down ? null : bad ? 312 : 6.4 + i + j,
      jitterMs: down ? null : bad ? 41 : 0.6,
      loss: down ? 100 : bad ? 7.5 : 0,
      reverseId: b.external ? "" : `l${j}${i}`,
      reverseState: b.external ? "" : "ok",
      oneWay: down,
    });
  }),
);
const stats = (l, k = 1) => ({
  sent: 1200,
  received: Math.round(1200 * (1 - l.loss / 100)),
  loss: l.loss,
  minMs: l.p50Ms && l.p50Ms * 0.8,
  p50Ms: l.p50Ms && l.p50Ms * k,
  p95Ms: l.p95Ms && l.p95Ms * k,
  maxMs: l.p95Ms && l.p95Ms * 1.4,
  jitterMs: l.jitterMs,
});
const states = { ok: 0, degraded: 0, down: 0, unreachable: 0, unknown: 0 };
for (const l of links) states[l.state]++;
const group = {
  id: "g1",
  name: "Sites",
  description: "Between every site and the upstream gateway",
  enabled: true,
  topology: "full",
  members: servers.map((s) => s.id),
  tags: [],
  hubs: [],
  pairs: [],
  targets: [{ name: "gateway.example.com", address: "gateway.example.com" }],
  method: "icmp",
  port: 0,
  intervalSeconds: 15,
  count: 5,
  size: 56,
  timeoutMs: 1000,
  maxLinks: 200,
  warnRttMs: 250,
  warnLoss: 5,
  warnJitterMs: 50,
  breaches: 3,
  recoveries: 3,
  alerts: true,
  capturePaths: true,
  revision: 2,
  links: states,
  possible: links.length,
  memberCount: 4,
  createdAt: at(9000),
  updatedAt: at(900),
};
const slow = links.find((l) => l.state === "degraded");
const wave = (i, base, amount) => base + Math.sin(i / 5) * amount;
const series = (from, base) =>
  Array.from({ length: 60 }, (_, i) => ({
    at: at(from - i * 6),
    ...stats(slow),
    p50Ms: wave(i, base, 3),
    p95Ms: wave(i, base * 1.6, 6) + (base > 40 && i > 40 ? 200 : 0),
    loss: base > 40 && i > 40 ? 8 : 0,
    jitterMs: wave(i, 2, 1),
  }));
const hop = (ttl, address, avgUs) => ({
  ttl,
  address,
  sent: 3,
  received: address ? 3 : 0,
  avgUs,
});
const history = ({ query }) => ({
  from: query.get("from"),
  to: query.get("to"),
  stepSeconds: 360,
  points: series(360, 60),
  summary: stats(slow),
  previous: series(720, 9),
  before: { ...stats(slow, 0.2), loss: 0 },
});
const answers = {
  "/network-quality": {
    links: states,
    oneWay: 1,
    groups: 1,
    servers: 4,
    probing: 3,
    worst: links.filter((l) => l.state !== "ok"),
    manage: true,
  },
  "/network-quality/groups": [group],
  "/network-quality/links": links,
  "/network-quality/matrix": {
    groupId: "g1",
    window: "1h",
    from: at(60),
    to: at(0),
    nodes,
    cells: links.map((l) => ({
      linkId: l.id,
      sourceId: l.sourceId,
      targetId: l.targetId || "target:gateway",
      state: l.state,
      oneWay: l.oneWay,
      now: stats(l),
      before: stats(l, 0.7),
    })),
  },
  "/network-quality/hosts": servers.map((s, i) => ({
    id: s.id,
    name: s.name,
    probes: i !== 3,
    addresses: i === 3 ? [] : [`10.0.${i}.4`, `203.0.113.${i + 10}`],
    peer: `203.0.113.${i + 10}`,
    address: i === 1 ? "198.51.100.7" : `203.0.113.${i + 10}`,
    override: i === 1 ? "198.51.100.7" : "",
    echoPort: 0,
    problem: "",
    planError: "",
    current: i !== 3,
    slowed: false,
    packetsPerSecond: i === 3 ? 0 : 1.3,
    lastResults: i === 3 ? null : at(0.3),
    groups: ["Sites"],
  })),
  "/network-quality/settings": {
    rawDays: 7,
    hourDays: 90,
    packetsPerSecond: 20,
    pathMinutes: 360,
    revision: 1,
    updatedBy: "",
    updatedAt: at(9000),
  },
  "POST /network-quality/preview": {
    servers: 4,
    links: 16,
    possible: 16,
    sampled: false,
    packetsPerSecond: 1.3,
    bitsPerSecond: 1900,
    withoutProbes: 1,
  },
  "POST /network-quality/groups": group,
  "POST /observe/slos": { id: "s1" },
};
for (const l of links) {
  answers["/network-quality/links/" + l.id] = l;
  answers[`/network-quality/links/${l.id}/history`] = history;
  answers[`/network-quality/links/${l.id}/paths`] = [
    {
      id: "p2",
      reason: "degraded",
      at: at(80),
      address: l.address,
      reached: true,
      hops: [
        hop(1, "10.0.0.1", 400),
        hop(2, "198.51.100.33", 41000),
        hop(3, "", 0),
        hop(4, "192.0.2.80", 88000),
        hop(5, l.address, 88400),
      ],
      error: "",
    },
    {
      id: "p1",
      reason: "baseline",
      at: at(900),
      address: l.address,
      reached: true,
      hops: [
        hop(1, "10.0.0.1", 380),
        hop(2, "192.0.2.1", 2100),
        hop(3, "192.0.2.17", 3900),
        hop(4, l.address, 6100),
      ],
      error: "",
    },
  ];
}

const base = "#observe/network-quality";
const app = await mockApp(answers);
try {
  const page = await app.open(base);
  const cell = page.getByRole("button", { name: /^edge-1 to db-1: 312 ms/ });
  await cell.waitFor();
  assert.match(await cell.getAttribute("aria-label"), /Degraded, .+ more than/);
  await app.shoot(page, "network-quality-overview");

  // A cell opens its link, and Back returns to the matrix.
  await cell.click();
  await page.getByRole("heading", { name: "edge-1 to db-1" }).waitFor();
  assert.ok(page.url().endsWith("?link=l02"), page.url());
  await page.getByText("3 Hops Changed").waitFor();
  assert.equal(await page.locator('.nq-hop[data-change="moved"]').count(), 2);
  await app.shoot(page, "network-quality-link");
  await page.getByRole("button", { name: "Create SLO" }).click();
  await page.getByText(/SLO created/).waitFor();
  assert.equal(
    app.calls.at(-1).body.sli.query,
    'wmi_netmesh_up{link_id="l02"}',
  );
  await page.goBack();
  await cell.waitFor();

  await page.getByRole("tab", { name: /^Links/ }).click();
  await page.getByRole("button", { name: "Filters" }).click();
  await page.getByRole("combobox", { name: /^State/ }).selectOption("down");
  assert.equal(
    await page
      .getByRole("table", { name: "Network links" })
      .or(page.locator("[aria-label='Network links'] table"))
      .first()
      .locator("tbody tr")
      .count(),
    1,
  );
  assert.ok(page.url().includes("tab=links&state=down"));
  await page.getByRole("combobox", { name: /^State/ }).selectOption("");
  await app.shoot(page, "network-quality-links");
  await page.getByRole("tab", { name: "Map" }).click();
  await page.getByRole("img", { name: /^Map of 5 servers/ }).waitFor();
  await app.shoot(page, "network-quality-map");
  await page.getByRole("tab", { name: /^Groups/ }).click();
  await page.getByText("Full Mesh").waitFor();
  await app.shoot(page, "network-quality-groups");
  await page.getByRole("tab", { name: /^Servers/ }).click();
  await page.getByText("Network Probes Off").waitFor();
  await app.shoot(page, "network-quality-servers");
  await page.getByRole("tab", { name: "Settings" }).click();
  await page.getByLabel(/^Keep Each Minute/).waitFor();
  await app.shoot(page, "network-quality-settings");

  // The form says what is missing, then what it would send.
  await page.getByRole("button", { name: "New Group" }).click();
  const form = page.getByRole("dialog");
  await form.getByText(/Choose at least one server or tag/).waitFor();
  await form.getByRole("textbox", { name: /^Name/ }).fill("Offices");
  for (const s of ["edge-1", "db-1"])
    await form.getByRole("checkbox", { name: s }).check();
  await form.getByText(/16 links/).waitFor();
  await app.shoot(page, "network-quality-group-form");
  await form.getByRole("button", { name: "Create Group" }).click();
  await form.waitFor({ state: "detached" });
  const sent = app.calls.at(-1);
  assert.equal(sent.path, "/network-quality/groups");
  assert.deepEqual(sent.body.members, ["e1", "e3"]);

  for (const hash of [base, base + "?tab=map", base + "?link=l02"])
    await app.narrow(hash);
  console.log("ok  network quality");
} finally {
  await app.close();
}
