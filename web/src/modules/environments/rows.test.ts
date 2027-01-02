import { assert, test } from "../observe/lib/testing";
import type { Environment, Health } from "../../lib/api";
import { environmentRow, parseSort, sortRows, type SortKey } from "./rows";

const env = (name: string, more: Partial<Environment> = {}) =>
  ({ id: name, name, kind: "docker", tags: [], ...more }) as Environment;
const health = (running: number, version = "29.0") =>
  ({ running, version, engine: "Docker" }) as Health;

const rows = [
  environmentRow(env("web-10", { tags: ["b"] }), health(3), undefined, {
    healthAt: 200,
  }),
  environmentRow(env("web-2"), undefined, "refused", { healthAt: 100 }),
  environmentRow(
    env("k8s", { kind: "kubernetes", tags: ["a"] }),
    health(12, "1.34"),
    undefined,
    undefined,
  ),
];
const order = (key: SortKey, down = false) =>
  sortRows(rows, { key, down })
    .map((r) => r.environment.name)
    .join();

test("an environment's row says its state, engine and last answer", () => {
  assert(rows[0].state === "Connected" && rows[0].engine === "Docker 29.0");
  assert(rows[1].state === "Unreachable" && rows[1].running === null);
  assert(rows[2].engine === "Kubernetes 1.34" && rows[2].seen === null);
});

test("rows sort by any column, with missing values last", () => {
  assert(order("name") === "k8s,web-2,web-10");
  assert(order("name", true) === "web-10,web-2,k8s");
  assert(order("workloads") === "web-10,k8s,web-2");
  assert(order("workloads", true) === "k8s,web-10,web-2");
  assert(order("seen", true) === "web-10,web-2,k8s");
  assert(order("tags") === "k8s,web-10,web-2");
});

test("a remembered sort is read, and nonsense is name order", () => {
  assert(parseSort("-seen").key === "seen" && parseSort("-seen").down);
  assert(parseSort("size").key === "name" && !parseSort("").down);
});

test("Windows without Docker is online, not unreachable", () => {
  const at = (seen: Date, windows = true) =>
    environmentRow(
      env("pc", {
        connection: {
          mode: "standard",
          checkinSeconds: 0,
          snapshotAt: null,
          lastSeen: seen.toISOString(),
          asleep: false,
          windows,
        },
      }),
      undefined,
      "Cannot connect to Docker: no pipe",
      undefined,
    );
  assert(at(new Date()).state === "Online");
  assert(at(new Date()).engine === "None");
  assert(at(new Date(0)).state === "Unreachable");
  assert(at(new Date(), false).state === "Unreachable");
});
