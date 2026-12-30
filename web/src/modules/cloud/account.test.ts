import { assert, test } from "../observe/lib/testing";
import {
  deleteBlock,
  difference,
  formatTags,
  letsIn,
  limitTone,
  monthDays,
  months,
  needsPlace,
  parseTags,
  resourceAbout,
  resourceProblem,
  ruleProblem,
  spendLabel,
  type Resource,
  type ResourceInput,
  type Spend,
} from "./account";
import { offered } from "./Create";
import { hoursText } from "./Pools";
import {
  changeBlock,
  interrupts,
  noPolicy,
  poolRoom,
  type Catalog,
  type CloudServer,
  type Connection,
} from "./model";

const spend = (over: Partial<Spend>): Spend => ({
  month: "2026-12",
  by: "pool",
  totals: [
    {
      key: "",
      label: "",
      currency: "EUR",
      servers: 1,
      spent: "10.00",
      forecast: "17.00",
    },
  ],
  rows: [],
  days: [
    { day: "2026-12-27", currency: "EUR", amount: "2.00" },
    { day: "2026-12-28", currency: "EUR", amount: "1.00" },
    { day: "2026-12-28", currency: "USD", amount: "9.00" },
  ],
  tags: [],
  since: "2026-11-20",
  restricted: false,
  ...over,
});

test("a month's days hold what was spent, and share out what is to come", () => {
  const days = monthDays(spend({}), "EUR", "2026-12-28");
  assert.equal(days.length, 31);
  assert.equal(days[26].spent, 2);
  assert.equal(days[27].spent, 1);
  assert.equal(days[27].forecast, 0);
  // 7.00 over the rest of today and three whole days.
  assert.equal(days[30].forecast, 2);
  assert.equal(days[30].spent, 0);
});

test("a month that is over has no forecast", () => {
  const days = monthDays(spend({ month: "2026-11" }), "EUR", "2026-12-28");
  assert.equal(days.length, 30);
  assert.ok(days.every((d) => d.forecast === 0));
});

test("months go back to the first day counted", () => {
  const now = new Date("2026-12-28T10:00:00Z");
  assert.equal(months("2026-10-20", now).join(), "2026-12,2026-11,2026-10");
  assert.equal(months("", now).join(), "2026-12");
  assert.equal(months("2000-01", now).length, 24);
});

test("what belongs to nothing is named", () => {
  assert.equal(spendLabel("pool", { key: "", label: "" }), "In No Pool");
  assert.equal(spendLabel("kind", { key: "ip", label: "ip" }), "IP Addresses");
  assert.equal(
    spendLabel("kind", { key: "server", label: "server" }),
    "Servers",
  );
  assert.equal(limitTone(79), "");
  assert.equal(limitTone(80), "warning");
  assert.equal(limitTone(100), "critical");
});

test("a small difference from the bill is fine, a large one is not", () => {
  assert.equal(difference("181.22", "179.90").text, "+1.32");
  assert.equal(difference("181.22", "179.90").tone, "good");
  assert.equal(difference("64.80", "51.10").tone, "warn");
  assert.equal(difference("10.00", "14.00").text, "-4.00");
});

const resource = (over: Partial<Resource>): Resource => ({
  id: "r",
  providerId: "p",
  provider: "hetzner",
  connection: "Main",
  kind: "volume",
  externalId: "7",
  name: "data",
  location: "fsn1",
  detail: "",
  sizeGb: 100,
  monthly: "4.40",
  currency: "EUR",
  inUse: false,
  status: "available",
  tags: {},
  protected: false,
  origin: "found",
  purpose: "",
  serverId: "",
  serverName: "",
  unusedSince: null,
  created: null,
  seenAt: null,
  waiting: false,
  ...over,
});

test("what is in use, protected or waiting cannot be deleted", () => {
  const c = { destroy: true };
  assert.equal(deleteBlock(resource({}), c, false), "");
  assert.equal(
    deleteBlock(resource({ inUse: true }), c, false),
    "This volume is in use.",
  );
  assert.equal(
    deleteBlock(resource({ kind: "ip", protected: true }), c, false),
    "The provider protects this IP address.",
  );
  assert.ok(deleteBlock(resource({ waiting: true }), c, false));
  assert.ok(deleteBlock(resource({}), c, true));
  assert.ok(deleteBlock(resource({}), { destroy: false }, false));
  assert.equal(resourceAbout(resource({})), "Volume · 100 GB · Main · fsn1");
});

test("a new resource is checked before it is sent", () => {
  const v: ResourceInput = {
    connection: "p",
    kind: "volume",
    name: "data",
    location: "fsn1",
    sizeGb: 50,
    serverId: "",
    publicKey: "",
    range: "",
    templateId: "",
  };
  assert.equal(resourceProblem(v, "hetzner"), "");
  assert.ok(resourceProblem({ ...v, name: "Data 1" }, "hetzner"));
  assert.ok(resourceProblem({ ...v, sizeGb: 5 }, "hetzner"));
  assert.ok(resourceProblem({ ...v, location: "" }, "hetzner"));
  assert.ok(resourceProblem({ ...v, kind: "ssh-key" }, "hetzner"));
  assert.equal(needsPlace({ kind: "network", serverId: "" }, "hetzner"), false);
  assert.equal(
    needsPlace({ kind: "network", serverId: "" }, "digitalocean"),
    true,
  );
  assert.equal(needsPlace({ kind: "ssh-key", serverId: "" }, "ovh"), true);
});

test("tags are read as they are written", () => {
  const r = parseTags("env=production, team=games,\nspot");
  assert.equal(r.problem, "");
  assert.equal(formatTags(r.tags), "env=production, spot, team=games");
  assert.ok(parseTags("Env=x").problem);
  assert.ok(parseTags("wmi-server=x").problem);
  assert.ok(
    parseTags(Array.from({ length: 11 }, (_, i) => "t" + i).join()).problem,
  );
});

test("a firewall template reads in one line", () => {
  const rule = (ports: string, protocol: "tcp" | "udp" | "icmp" = "tcp") => ({
    protocol,
    ports,
    sources: [] as string[],
    description: "",
  });
  assert.equal(
    letsIn([
      rule("443"),
      rule("27000-27100", "udp"),
      rule("", "icmp"),
      { ...rule("22"), sources: ["198.51.100.0/24"] },
    ]),
    "443; 27000-27100/udp; ICMP; 22 from 198.51.100.0/24",
  );
  assert.equal(ruleProblem(rule("443")), "");
  assert.ok(ruleProblem(rule("70000")));
  assert.ok(ruleProblem(rule("200-100")));
  assert.ok(ruleProblem(rule("ssh")));
});

test("sizes are the ones a location has within the rails, cheapest first", () => {
  const t = (id: string, price: string, allowed = true) => ({
    id,
    name: id,
    vcpus: 2,
    memoryMb: 4096,
    diskGb: 40,
    monthly: price,
    hourly: "0",
    prices: { fsn1: price } as Record<string, string>,
    deprecated: false,
    allowed,
  });
  const c: Catalog = {
    types: [t("big", "20"), t("small", "4"), t("huge", "1", false)],
    locations: [],
    images: [],
    currency: "EUR",
    readAt: null,
  };
  assert.equal(
    offered(c, "fsn1")
      .map((x) => x.id)
      .join(),
    "small,big",
  );
  assert.equal(offered(c, "hel1").length, 0);
});

test("a pool's room is what its servers report", () => {
  const host = {
    kind: "pterodactyl",
    memoryMb: 8000,
    usedMb: 6000,
    freePorts: 4,
    guests: 3,
    players: 12,
    maintenance: false,
    at: "",
  };
  assert.equal(poolRoom([{ drainAt: null }]), null);
  const r = poolRoom([
    { host, drainAt: null },
    { host: { ...host, usedMb: 2000 }, drainAt: null },
  ]);
  assert.equal(r?.percent, 50);
  assert.equal(r?.freeMb, 8000);
  assert.equal(r?.guests, 6);
});

test("a pool's hours are written out", () => {
  assert.equal(hoursText(noPolicy()), "Always");
  assert.equal(
    hoursText({
      ...noPolicy("Europe/Berlin"),
      fromHour: 6,
      toHour: 2,
      days: [5, 6],
    }),
    "06:00 to 02:00, Fri, Sat (Europe/Berlin)",
  );
});

test("the newer changes say why they are not possible", () => {
  const s = {
    kind: "managed",
    state: "enrolled",
    status: "running",
    poolId: "",
    protected: false,
    providerProtected: false,
    rescue: false,
  } as CloudServer;
  const c = { actions: true, destroy: true } as Connection;
  const all = ["reboot", "rescue", "rebuild", "snapshot"];
  const why = (
    kind: Parameters<typeof changeBlock>[3],
    over: Partial<CloudServer> = {},
    can = all,
  ) => changeBlock({ ...s, ...over }, c, false, kind, can);
  assert.equal(why("reboot"), "");
  assert.equal(why("snapshot", { poolId: "p" }), "");
  assert.ok(why("rebuild", { poolId: "p" }));
  assert.ok(why("rebuild", { protected: true }));
  assert.ok(why("unrescue"));
  assert.equal(why("unrescue", { rescue: true }), "");
  assert.ok(why("rescue", {}, ["reboot"]));
  assert.ok(why("reboot", { status: "off" }));
  assert.ok(interrupts("rebuild"));
  assert.equal(interrupts("snapshot"), false);
});
