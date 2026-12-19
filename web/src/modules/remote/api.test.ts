import { assert, test } from "../observe/lib/testing";
import {
  allTags,
  handOff,
  takeHandoff,
  filterConnections,
  folderTree,
  jumpNote,
  launchHash,
  launchRequest,
  linkedConnection,
  parseTags,
  targetText,
  type Catalogue,
  type RemoteConnection,
} from "./api";

const conn = (c: Partial<RemoteConnection>): RemoteConnection => ({
  id: "x",
  source: "saved",
  name: "x",
  protocol: "ssh",
  environmentId: "e1",
  environment: "edge-01",
  port: 22,
  tags: [],
  favourite: false,
  launchable: true,
  ...c,
});

const cat: Catalogue = {
  manage: false,
  folders: [
    { id: "servers", name: "Servers", automatic: true },
    { id: "p", name: "Production" },
    { id: "db", name: "Databases", parentId: "p" },
    { id: "lab", name: "Lab" },
  ],
  connections: [
    conn({
      id: "server:e1",
      source: "inventory",
      name: "edge-01",
      folderId: "servers",
    }),
    conn({
      id: "a",
      name: "Orders DB",
      folderId: "db",
      host: "10.0.0.5",
      tags: ["prod", "eu"],
      favourite: true,
    }),
    conn({
      id: "b",
      name: "Office Desktop",
      folderId: "lab",
      protocol: "rdp",
      host: "10.20.0.15",
      port: 3389,
      tags: ["office"],
    }),
  ],
};

test("filters by view, folder below, words and tag", () => {
  const ids = (v: string, q = "", t = "") =>
    filterConnections(cat, v, q, t).map((c) => c.id);
  assert.deepEqual(ids("all"), ["server:e1", "a", "b"]);
  assert.deepEqual(ids("favourites"), ["a"]);
  assert.deepEqual(ids("p"), ["a"], "a folder includes the folders below it");
  assert.deepEqual(ids("servers"), ["server:e1"]);
  assert.deepEqual(ids("all", "rdp"), ["b"]);
  assert.deepEqual(ids("all", "orders 10.0"), ["a"]);
  assert.deepEqual(ids("all", "", "eu"), ["a"]);
  assert.deepEqual(ids("lab", "", "eu"), []);
  assert.deepEqual(allTags(cat), ["eu", "office", "prod"]);
});

test("folder tree nests in order and survives a loop", () => {
  const tree = folderTree(cat.folders).map((n) => `${n.depth}:${n.folder.id}`);
  assert.deepEqual(tree, ["0:servers", "0:p", "1:db", "0:lab"]);
  const loop = folderTree([
    { id: "a", name: "A", parentId: "b" },
    { id: "b", name: "B", parentId: "a" },
  ]);
  assert.ok(loop.length <= 2);
});

test("a launch names the connection's own server", () => {
  assert.deepEqual(launchRequest(cat.connections[1]), {
    connectionId: "a",
    environmentId: "e1",
    target: "server",
  });
  assert.equal(targetText(cat.connections[0]), "edge-01");
  assert.equal(targetText(cat.connections[1]), "10.0.0.5 via edge-01");
  assert.equal(
    targetText(conn({ host: "db", port: 2222 })),
    "db:2222 via edge-01",
  );
  assert.equal(targetText(conn({ login: "deploy" })), "deploy on edge-01");
});

test("links open the page with a connection", () => {
  const hash = launchHash("server:e1");
  assert.equal(hash, "#Remote%20connections?connection=server%3Ae1&open=1");
  assert.deepEqual(linkedConnection(hash), {
    id: "server:e1",
    open: true,
    handoff: "",
  });
  assert.deepEqual(linkedConnection("#Remote%20connections"), {
    id: "",
    open: false,
    handoff: "",
  });
  assert.deepEqual(parseTags(" prod, eu ,prod,, "), ["prod", "eu"]);
});

test("only this app's own new tab launches without asking", () => {
  const data = new Map<string, string>();
  const store = {
    get length() {
      return data.size;
    },
    key: (i: number) => [...data.keys()][i] ?? null,
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => void data.set(k, v),
    removeItem: (k: string) => void data.delete(k),
  };
  const now = 1_000_000;
  const token = handOff("c1", store, now);
  const link = linkedConnection(launchHash("c1", token));
  assert.equal(link.handoff, token);
  // A token works once, for its own connection, within a minute.
  assert.equal(takeHandoff(token, "c2", store, now), false);
  const again = handOff("c1", store, now);
  assert.equal(takeHandoff(again, "c1", store, now + 1000), true);
  assert.equal(takeHandoff(again, "c1", store, now + 1000), false);
  const late = handOff("c1", store, now);
  assert.equal(takeHandoff(late, "c1", store, now + 61_000), false);
  // A link from elsewhere has no token, or a made-up one.
  assert.equal(takeHandoff("", "c1", store, now), false);
  assert.equal(
    takeHandoff("00000000-0000-4000-8000-000000000000", "c1", store, now),
    false,
  );
  // Stale tokens are cleared when the next one is made.
  handOff("c1", store, now + 120_000);
  assert.equal(data.size, 1);
});

test("a server that cannot jump says why in words", () => {
  assert.equal(jumpNote("edge-01", "allowed"), "");
  assert.match(jumpNote("edge-01", "off"), /does not allow jumps/);
  assert.match(jumpNote("edge-01", "unknown"), /older than this version/);
  assert.match(jumpNote("edge-01", undefined), /Upgrade it/);
});
