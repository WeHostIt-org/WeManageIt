import { assert, test } from "../lib/testing";
import { every, failed, newDevice, shown, summary } from "./snmp";

test("says how often a device is read", () => {
  assert.deepEqual([45, 60, 300, 3600, 7200, 90].map(every), [
    "every 45 s",
    "every minute",
    "every 5 min",
    "every hour",
    "every 2 hours",
    "every 90 s",
  ]);
});
test("sums up a device without its usual port", () => {
  assert.equal(shown("10.0.0.2:161"), "10.0.0.2");
  assert.equal(shown("10.0.0.2:1161"), "10.0.0.2:1161");
  assert.equal(
    summary({
      ...newDevice(),
      address: "10.0.0.2:161",
      oids: [{ oid: "1.3.6", metric: "a", type: "gauge" }],
    }),
    "10.0.0.2, SNMPv3, system, interfaces and 1 own OID, every minute",
  );
  assert.equal(failed(1), "");
  assert.equal(failed(3), ", 3 times in a row");
});
