import { assert, test } from "../lib/testing";
import {
  brokerChoice,
  kept,
  newSubscription,
  rowText,
  topicLabels,
} from "./broker";

test("names the labels a topic gives, once each", () => {
  assert.deepEqual(
    topicLabels(["factory/{line}/{machine}/state", "plant/{line}/#"]),
    ["line", "machine"],
  );
  assert.deepEqual(topicLabels(["orders.created"]), []);
});
test("writes what a message becomes", () => {
  assert.equal(
    rowText({ metric: "temp", labels: { line: "l1", m: "2" }, value: 4.5 }),
    'temp{line="l1", m="2"} 4.5',
  );
  assert.equal(rowText({ metric: "up", labels: {}, value: 0 }), "up 0");
  assert.equal(rowText({ labels: { topic: "a" }, body: "hello" }), "hello");
});
test("sends only what the signal uses", () => {
  const m = newSubscription().config.mapping;
  assert.deepEqual(
    kept({
      ...m,
      metrics: [
        { name: "temp", value: "" },
        { name: "", value: "" },
      ],
    }),
    {
      format: "auto",
      signal: "metrics",
      metrics: [{ name: "temp", value: "$" }],
    },
  );
  assert.deepEqual(kept({ ...m, signal: "logs", level: "sev" }), {
    format: "auto",
    signal: "logs",
    body: "$",
    level: "sev",
  });
});
test("tells a Connection from an address", () => {
  assert.equal(
    brokerChoice("kafka", { workspaceId: "w", connectionId: "c" }),
    "w/c",
  );
  assert.equal(brokerChoice("nats", { addresses: "n:4222" }), "own:nats");
});
