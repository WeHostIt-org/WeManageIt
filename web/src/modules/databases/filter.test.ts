import { assert, test } from "../observe/lib/testing";
import { filterDatabases, hostOf, noFilter, type Instance } from "./model";

const db = (name: string, more: Partial<Instance>) =>
  ({
    name,
    engine: "postgres",
    source: "discovered",
    status: "monitored",
    environmentName: "",
    host: "",
    container: "",
    image: "",
    stackName: "",
    database: "",
    version: "",
    ...more,
  }) as Instance;
const list = [
  db("Core", { source: "core", status: "core" }),
  db("shop", { environmentName: "web-1", container: "shop-db" }),
  db("cache", { engine: "valkey", environmentName: "web-1", status: "found" }),
  db("ledger", { source: "manual", host: "db.example.com" }),
];
const names = (f: Partial<typeof noFilter>) =>
  filterDatabases(list, { ...noFilter, ...f })
    .map((i) => i.name)
    .join();

test("databases are found by host, engine, state and words", () => {
  assert(names({}) === "Core,shop,cache,ledger");
  assert(names({ host: "web-1" }) === "shop,cache");
  assert(names({ host: "web-1", engine: "valkey" }) === "cache");
  assert(names({ status: "monitored" }) === "shop,ledger");
  assert(names({ query: "WEB-1 postgresql" }) === "shop");
  assert(
    names({ query: "shop-db" }) === "shop" &&
      names({ query: "nowhere" }) === "",
  );
  assert(hostOf(list[0]) === "Core" && hostOf(list[3]) === "db.example.com");
});
