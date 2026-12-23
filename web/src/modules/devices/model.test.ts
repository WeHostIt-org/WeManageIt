import { test } from "node:test";
import assert from "node:assert/strict";
import {
  assetsCSV,
  matches,
  parseSoftware,
  softwareLines,
  updatesText,
  type Asset,
  type Device,
} from "./model";

test("software is written one to a line and read back", () => {
  const list = [{ name: "openssl", version: "3.0.2" }, { name: "vim*" }];
  assert.equal(softwareLines(list), "openssl 3.0.2\nvim*");
  assert.deepEqual(parseSoftware(" openssl  3.0.2 \n\nvim*"), list);
});

test("updates that were not checked are not shown as none", () => {
  assert.equal(updatesText({ updates: null, security: null }), "Not checked");
  assert.equal(updatesText({ updates: 0, security: 0 }), "Up to date");
  assert.equal(updatesText({ updates: 5, security: 2 }), "5 (2 security)");
  assert.equal(updatesText({ updates: 5, security: 0 }), "5");
});

test("the filter needs every word", () => {
  const d = {
    name: "laptop-7",
    user: "sam",
    system: "Debian 13",
    vendor: "",
    model: "",
    serial: "",
    location: "Berlin",
    tags: ["sales"],
    groups: [{ id: "g", name: "Pilot" }],
  } as unknown as Device;
  assert.ok(matches(d, "SAM debian"));
  assert.ok(matches(d, "pilot sales"));
  assert.ok(!matches(d, "sam ubuntu"));
});

test("the report keeps a formula as text", () => {
  const a = { device: "=1+1", supplier: 'A, "B"', cost: 12.5 } as Asset;
  const line = assetsCSV([a]).split("\n")[1];
  assert.ok(line.startsWith("'=1+1,"));
  assert.ok(line.includes('"A, ""B"""') && line.includes("12.5"));
});
