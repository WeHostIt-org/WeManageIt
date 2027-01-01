import { assert, test } from "../observe/lib/testing";
import {
  ageOf,
  budgetFor,
  debts,
  exactly,
  linesTotal,
  monthAfter,
  paidState,
  periodText,
  sendable,
  signed,
  type Invoice,
  type InvoiceLine,
} from "./bookkeeping";

const invoice = (more: Partial<Invoice>) =>
  ({
    companyId: "a",
    company: "A",
    state: "sent",
    amount: "100.00",
    open: "100.00",
    late: 0,
    ...more,
  }) as Invoice;

test("amounts below nothing are read and written", () => {
  assert.equal(signed("-20.50"), -2050n);
  assert.equal(signed("20.5"), 2050n);
  assert.equal(exactly(-2050n), "-20.50");
  const line = (quantity: string, price: string) =>
    ({ quantity, price }) as InvoiceLine;
  assert.equal(linesTotal([line("1.5", "100"), line("1", "-20.25")]), 12975n);
});

test("what customers owe is grouped by how late it is", () => {
  assert.deepEqual(
    [0, 1, 30, 31, 90, 91, 400].map(ageOf),
    [0, 1, 1, 2, 3, 4, 4],
  );
  const list = debts([
    invoice({ late: 3 }),
    invoice({ late: 40, open: "50.00" }),
    invoice({ companyId: "b", company: "B", late: 95 }),
    invoice({ companyId: "c", open: "0.00" }),
    invoice({ companyId: "d", state: "void" }),
  ]);
  assert.deepEqual(
    list.map((d) => [d.companyId, d.sum, d.worst.late]),
    [
      ["b", 10000n, 95],
      ["a", 15000n, 40],
    ],
  );
  assert.deepEqual(list[1].by, [0n, 10000n, 5000n, 0n, 0n]);
});

test("an invoice says what is open", () => {
  assert.deepEqual(paidState(invoice({ late: 1 })), ["bad", "1 Day Late"]);
  assert.deepEqual(paidState(invoice({ open: "10.00" })), [
    "warn",
    "Partly Paid",
  ]);
  assert.deepEqual(paidState(invoice({ open: "0.00", late: 0 })), [
    "good",
    "Paid",
  ]);
  const draft = { state: "draft", total: "5.00", check: "" } as Invoice;
  assert.equal(sendable(draft), true);
  assert.equal(sendable({ ...draft, check: "order" }), false);
  assert.equal(sendable({ ...draft, total: "-5.00" }), false);
  assert.equal(sendable({ ...draft, state: "failed" }), true);
});

test("months and periods", () => {
  assert.equal(monthAfter("2026-12", 1), "2027-01");
  assert.equal(monthAfter("2027-01", -1), "2026-12");
  assert.equal(
    periodText({ per: "quarter", from: "2027-04-01" }),
    "Quarter 2, 2027",
  );
  assert.equal(periodText({ per: "year", from: "2027-01-01" }), "2027");
  assert.equal(
    budgetFor({ kind: "expenses", category: "Travel", ofName: "Support" }),
    "Expenses, Travel, Support",
  );
  assert.equal(
    budgetFor({ kind: "purchases", category: "", ofName: "" }),
    "Purchases, all teams",
  );
});
