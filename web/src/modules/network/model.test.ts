import { assert, test } from "../observe/lib/testing";
import {
  columnsOf,
  freeText,
  lanes,
  optionName,
  parseFields,
  fieldsText,
  place,
  showValue,
  side,
  title,
  usedTone,
  type Elevation,
  type Kind,
  type NetObject,
  type Slot,
  type Topology,
} from "./model";

const object = (over: Partial<NetObject> = {}): NetObject => ({
  id: "1",
  kind: "devices",
  name: "sw-1",
  values: {},
  refs: {},
  description: "",
  tags: [],
  fields: {},
  source: "manual",
  lastSeen: null,
  version: 1,
  updatedAt: "",
  updatedBy: "",
  canWrite: true,
  ...over,
});

test("labels are in title case", () => {
  assert.equal(title("access point"), "Access Point");
  assert.equal(title("dhcp"), "DHCP");
  assert.equal(title("in stock"), "In Stock");
});

test("a list shows references by name and leaves empty values out", () => {
  const o = object({
    values: { site: "9", unit: null, pool: false, role: "access point" },
    refs: { site: { id: "9", name: "Lab" } },
  });
  const f = (key: string, type: "ref" | "number" | "bool" | "choice") =>
    showValue(o, { key, label: key, type });
  assert.equal(f("site", "ref"), "Lab");
  assert.equal(f("unit", "number"), "");
  assert.equal(f("pool", "bool"), "");
  assert.equal(f("role", "choice"), "Access Point");
  const k: Kind = {
    key: "racks",
    label: "Racks",
    singular: "Rack",
    fields: [
      { key: "units", label: "Units", type: "number" },
      { key: "site", label: "Site", type: "ref" },
      { key: "name", label: "Name", type: "text" },
    ],
  };
  assert.deepEqual(
    columnsOf(k).map((c) => c.key),
    ["site", "units"],
  );
  assert.equal(
    optionName(
      object({
        kind: "interfaces",
        name: "eth0",
        refs: { device: { id: "1", name: "web" } },
      }),
    ),
    "web / eth0",
  );
});

test("custom fields go to text and back", () => {
  const fields = { owner: "net: core", b: "" };
  assert.deepEqual(parseFields(fieldsText(fields)), fields);
  assert.ok(String(parseFields("no colon")).includes("no colon"));
});

test("free space stays readable for IPv6", () => {
  assert.equal(freeText({ free: "250", size: "254" }), "250 of 254 free");
  assert.ok(
    freeText({
      free: "18446744073709551615",
      size: "18446744073709551615",
    }).startsWith("about 10^19"),
  );
  assert.equal(usedTone(95), "critical");
  assert.equal(usedTone(80), "warning");
  assert.equal(usedTone(10), "");
});

test("a rack is drawn from the top, each side for itself", () => {
  const slot = (name: string, unit: number, height: number, face: string) =>
    ({ ...object({ id: name, name }), unit, height, face }) as Slot;
  const e = {
    units: 6,
    slots: [
      slot("a", 5, 2, "front"),
      slot("b", 1, 1, "both"),
      slot("c", 5, 1, "rear"),
    ],
  } as Elevation;
  const text = (face: "front" | "rear") =>
    side(e, face)
      .map((c) => `${c.unit}:${c.slot?.name ?? "-"}`)
      .join(" ");
  assert.equal(text("front"), "5:a 4:- 3:- 2:- 1:b");
  assert.equal(text("rear"), "6:- 5:c 4:- 3:- 2:- 1:b");
});

test("the map puts routers above switches above the rest", () => {
  const node = (id: string, role: string) => ({
    id,
    name: id,
    role,
    site: "",
    status: "active",
  });
  const t: Topology = {
    nodes: [
      ...Array.from({ length: 9 }, (_, i) => node("s" + i, "server")),
      node("sw", "switch"),
      node("r", "router"),
    ],
    links: [],
    truncated: false,
  };
  const p = place(t);
  const y = (id: string) => p.nodes.find((n) => n.id === id)!.y;
  assert.ok(y("r") < y("sw") && y("sw") < y("s0") && y("s0") < y("s8"));
  assert.ok(p.nodes.every((n) => n.x >= 0 && n.x < p.width && n.y < p.height));
});

test("the VLAN map shows the free numbers between VLANs", () => {
  const v = (vid: number) => object({ id: "v" + vid, values: { vid } });
  assert.equal(
    lanes([v(30), v(10), v(11)])
      .map((l) => (l.vlan ? String(l.from) : `${l.from}-${l.to}`))
      .join(" "),
    "1-9 10 11 12-29 30 31-4094",
  );
});
