import { assert, test } from "../observe/lib/testing";
import {
  billState,
  cash,
  contractState,
  exact,
  lineTotal,
  listOf,
  orderState,
  overLimit,
  plain,
  sumUp,
  untilText,
  type Bill,
  type Order,
  type SoldLine,
} from "./money";

const line = (v: Partial<SoldLine>): SoldLine => ({
  serviceId: "",
  name: "Managed Server",
  billed: "month",
  quantity: "1",
  price: "0",
  cost: "0",
  servers: false,
  ...v,
});

test("amounts are exact, and what is no amount counts as nothing", () => {
  assert.equal(cash("1250.5"), 125050n);
  assert.equal(cash("12."), 1200n);
  assert.equal(cash("1,200"), 0n);
  assert.equal(cash("-5"), 0n);
  assert.equal(exact(125005n), "1250.05");
  assert.equal(plain("4.00"), "4");
  assert.equal(plain("2.50"), "2.5");
  assert.equal(plain("100"), "100");
});

test("a quote adds up like on the server", () => {
  assert.equal(lineTotal({ price: "0.33", quantity: "1.5" }), 50n);
  const s = sumUp(
    [
      line({ quantity: "9", price: "149", cost: "61" }),
      line({ billed: "once", price: "900", cost: "300" }),
      line({ billed: "hour", quantity: "10", price: "120", cost: "55" }),
    ],
    "8",
  );
  assert.equal(s.month, 123372n);
  assert.equal(s.once, 82800n);
  assert.equal(s.monthCost, 54900n);
  // The margin is that of what repeats.
  assert.equal(s.margin?.toFixed(2), "55.50");
  assert.equal(sumUp([], "").margin, null);
  assert.equal(
    sumUp([line({ billed: "once", price: "100", cost: "25" })], "0").margin,
    75,
  );
});

test("a claim is above its limit, for each person where it says so", () => {
  const limits = [
    { category: "Meals", most: "60.00", person: true },
    { category: "Other", most: "0.00", person: false },
  ];
  const e = { category: "Meals", amount: "128.40", people: 2 };
  assert.equal(overLimit(limits, e), 840n);
  assert.equal(overLimit(limits, { ...e, people: 3 }), 0n);
  assert.equal(overLimit(limits, { ...e, category: "Other" }), 0n);
});

test("a list of things to buy is read by its lines", () => {
  assert.deepEqual(
    listOf("6 NVMe Disk 3.84 TB\n\n 2 x Drive Caddy\nLabel tape").map((l) => [
      l.quantity,
      l.name,
    ]),
    [
      [6, "NVMe Disk 3.84 TB"],
      [2, "Drive Caddy"],
      [1, "Label tape"],
    ],
  );
});

test("states say what they mean", () => {
  assert.equal(untilText("2027-01-31", "2026-12-31"), "In 31 days");
  assert.equal(untilText("2026-12-30", "2026-12-31"), "1 day ago");
  assert.deepEqual(
    contractState({ state: "renewal", startsOn: "", endsOn: "" }),
    ["warn", "Renewal Due"],
  );
  const bill = { state: "new", check: "copy" } as Bill;
  assert.equal(billState(bill, "CAD")[1], "Second Copy");
  assert.equal(billState({ ...bill, state: "aside" }, "CAD")[1], "Set Aside");
  const order = { state: "ordered", lines: [{ received: 0 }] } as Order;
  assert.equal(orderState(order)[1], "Ordered");
  order.lines[0].received = 1;
  assert.equal(orderState(order)[1], "Partly Received");
});
