import { assert, test } from "../observe/lib/testing";
import {
  composeLimits,
  cores,
  filterContainers,
  limitText,
  size,
  target,
  type SizedContainer,
} from "./model";

const usage = { p50: 0, p95: 0, p99: 0, peak: 0 };
const container = (more: Partial<SizedContainer>): SizedContainer => ({
  serverId: "e1",
  server: "edge-1",
  name: "shop-web-1",
  stack: "shop",
  stackId: "s1",
  service: "web",
  cpu: { usage, limit: 2, recommended: 0.5, change: "lower" },
  memory: { usage, limit: 2 ** 30, recommended: 2 ** 30, change: "keep" },
  throttledPercent: null,
  outOfMemory: null,
  restarts: null,
  evidence: { from: "", to: "", coverage: 100, confidence: "high" },
  verdict: "lower",
  reasons: [],
  canApply: false,
  request: "",
  ...more,
});

test("limits in words", () => {
  assert.equal(limitText(null, cores), "Not reported");
  assert.equal(limitText(0, size), "No limit");
  assert.equal(limitText(1, cores), "1 CPU");
  assert.equal(size(256 * 2 ** 20), "256 MiB");
  assert.equal(size(1.5 * 2 ** 30), "1.5 GiB");
});

test("a Compose file gets the limits to set, and keeps one that is right", () => {
  const c = container({});
  assert.equal(target(c.memory), 2 ** 30);
  assert.equal(
    composeLimits(c),
    "services:\n  web:\n    cpus: 0.5\n    mem_limit: 1024m",
  );
});

test("containers by words and by what there is to change", () => {
  const list = [
    container({}),
    container({ name: "cache", stack: "", verdict: "keep" }),
  ];
  assert.equal(filterContainers(list, "", "changes").length, 1);
  assert.equal(filterContainers(list, "", "all").length, 2);
  assert.equal(filterContainers(list, "edge cache", "all")[0].name, "cache");
  assert.equal(filterContainers(list, "nothing", "all").length, 0);
});
