import { assert, test } from "../observe/lib/testing";
import {
  filterServers,
  firstPage,
  kindLabels,
  kindTone,
  memory,
  money,
  noFilters,
  PHONE_ROWS,
  railsSet,
  statusLabel,
  totals,
  type CloudServer,
} from "./model";

const server = (over: Partial<CloudServer>): CloudServer => ({
  id: "1",
  providerId: "p1",
  provider: "hetzner",
  connection: "Main",
  externalId: "1001",
  name: "web-1",
  origin: "found",
  kind: "unmanaged",
  ownership: "untagged",
  state: "present",
  status: "running",
  type: "cx22",
  location: "nbg1",
  image: "ubuntu-24.04",
  vcpus: 2,
  memoryMb: 4096,
  diskGb: 40,
  monthly: "3.79",
  currency: "EUR",
  ipv4: "203.0.113.5",
  ipv6: "",
  tags: {},
  providerProtected: false,
  protected: false,
  volumes: 0,
  environmentId: "",
  environmentName: "",
  poolId: "",
  providerCreated: null,
  seenAt: null,
  goneAt: null,
  createdBy: "",
  createdAt: "2026-12-01T10:00:00Z",
  version: 1,
  ...over,
});

test("every kind has words, and unknown is never shown as good", () => {
  assert.equal(kindLabels.agent, "Agent Only");
  assert.equal(kindTone("managed"), "good");
  assert.equal(kindTone("unknown"), "warn");
  assert.equal(statusLabel("weird"), "Unknown");
});

test("filters match name, address and linked Server", () => {
  const list = [
    server({}),
    server({ id: "2", name: "db", kind: "managed", ipv4: "198.51.100.9" }),
    server({ id: "3", name: "x", environmentName: "billing-api" }),
  ];
  assert.equal(
    filterServers(list, { ...noFilters, search: "198.51" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, kind: "managed" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, search: "billing" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, connection: "p2" }).length,
    0,
  );
});

test("money never shows an unknown amount as zero", () => {
  assert.equal(money("0.00", "EUR"), "Unknown");
  assert.equal(money("3.79", "EUR"), "3.79 EUR");
  assert.equal(totals({ USD: "6.00", EUR: "11.37" }), "11.37 EUR, 6.00 USD");
  assert.equal(totals({}), "None");
  assert.equal(memory(4096), "4 GB");
  assert.equal(memory(512), "512 MB");
});

test("changes need every rail", () => {
  const rails = {
    maxServers: 2,
    maxVcpus: 4,
    maxMemoryGb: 8,
    maxMonthly: "20",
  };
  assert.ok(railsSet(rails));
  assert.ok(!railsSet({ ...rails, maxMonthly: "0" }));
  assert.ok(!railsSet({ ...rails, maxServers: 0 }));
});

test("phones see a first page until Show All", () => {
  const rows = Array.from({ length: 50 }, (_, i) => i);
  assert.equal(firstPage(rows, true, false).length, PHONE_ROWS);
  assert.equal(firstPage(rows, true, true).length, 50);
  assert.equal(firstPage(rows, false, false).length, 50);
});
