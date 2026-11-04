import { assert, test } from "../observe/lib/testing";
import { matches } from "../../lib/live";
import {
  ecosystemLabel,
  hostNote,
  liveKeys,
  query,
  searchQuery,
  whereLabel,
} from "./model";

test("query leaves out empty filters", () => {
  assert.equal(
    query({ q: " ssl ", name: "", version: ">=3.0.10" }, { limit: 200 }),
    "?q=ssl&version=%3E%3D3.0.10&limit=200",
  );
  assert.equal(query({ q: "", name: "" }), "");
});

test("searchQuery turns filters into in:software terms", () => {
  assert.equal(
    searchQuery({ name: "openssl", version: "3.0.*", q: "lib ssl" }),
    "in:software name:openssl version:3.0.* lib ssl",
  );
  assert.equal(
    searchQuery({ license: "GPL 2.0" }),
    'in:software license:"GPL 2.0"',
  );
  assert.equal(searchQuery({}), "in:software");
});

test("labels", () => {
  assert.equal(ecosystemLabel("deb"), "Debian");
  assert.equal(ecosystemLabel("swift"), "swift");
  assert.equal(ecosystemLabel(""), "Other");
  assert.equal(
    whereLabel({ serverId: "s", kind: "host", resource: "shop" }),
    "Host packages",
  );
  assert.equal(
    whereLabel({ serverId: "s", kind: "container", resource: "web-1" }),
    "web-1",
  );
  assert.equal(
    whereLabel({ serverId: "s", kind: "image", resource: "nginx:1" }),
    "Image nginx:1",
  );
});

test("hostNote explains missing host packages on Servers only", () => {
  const scanned = "2026-11-01T00:00:00Z";
  assert.match(
    hostNote({ kind: "server", host: "not-agent", scanned }),
    /-host-root/,
  );
  assert.equal(
    hostNote({ kind: "server", host: "failed", hostError: "no dpkg", scanned }),
    "Host packages could not be read at the last scan: no dpkg",
  );
  assert.equal(hostNote({ kind: "server", host: "covered", scanned }), "");
  assert.equal(hostNote({ kind: "stack", host: "not-agent", scanned }), "");
  assert.equal(hostNote({ kind: "server", host: "" }), "");
});

test("software views follow their Server's scans and re-indexing", () => {
  const keys = liveKeys("s1");
  const hit = (changed: string) => keys.some((k) => matches(k, changed));
  assert.ok(hit("api:/vulnerabilities/software/servers/s1"));
  assert.ok(hit("api:/vulnerabilities/software/index"));
  assert.ok(!hit("api:/vulnerabilities/software/servers/s2"));
  // The fleet page follows every Server.
  assert.ok(
    matches(
      "api:/vulnerabilities/software",
      "api:/vulnerabilities/software/servers/s2",
    ),
  );
});
