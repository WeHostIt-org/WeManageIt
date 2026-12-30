import { assert, test } from "../observe/lib/testing";
import {
  accountState,
  addable,
  budget,
  change,
  connectedIn,
  daysIn,
  isSignInAddress,
  money,
  pickPerson,
  signInState,
  type Account,
  type Connection,
  type Grant,
} from "./model";

const now = Date.parse("2026-12-29T12:00:00Z");
const c = {
  id: "c1",
  state: "connected",
  message: "",
  expiresAt: null,
} as Connection;
const a = {
  id: "a1",
  status: "active",
  listed: true,
  message: "",
  readAt: "2026-12-29T11:00:00Z",
} as Account;

test("amounts are millionths of their own currency", () => {
  assert.match(money(11_580_000, "USD"), /11[.,]58/);
  assert.match(money(1_234_000_000, "JPY"), /1.?234$/);
  assert.match(money(1_234_560_000, "EUR", true), /1.?235/);
  assert.match(money(5_000_000, ""), /^5$/);
  const b = { currency: "USD", budget: 175_000_000 };
  assert.match(budget({ ...b, budgetKind: "daily" }), /175.* a day$/);
  assert.match(budget({ ...b, budgetKind: "total" }), /175.* in total$/);
  assert.equal(
    budget({ ...b, budget: null, budgetKind: "" }),
    "Set lower down",
  );
});

test("a period is compared with the one before it", () => {
  assert.equal(change(112, 100, 7), "Up 12% on the 7 days before");
  assert.equal(change(50, 100, 30), "Down 50% on the 30 days before");
  assert.equal(change(100, 100, 7), "As in the 7 days before");
  assert.equal(change(5, 0, 7), "Nothing in the 7 days before");
});

test("a sign-in says when it ends", () => {
  const at = (expiresAt: string) => signInState({ ...c, expiresAt }, now)[1];
  assert.equal(signInState(c, now)[1], "Connected");
  assert.equal(at("2027-02-20T12:00:00Z"), "Connected");
  assert.equal(at("2027-01-03T13:00:00Z"), "Sign-in ends in 5 days");
  assert.equal(at("2026-12-30T13:00:00Z"), "Sign-in ends in 1 day");
  assert.equal(at("2026-12-29T20:00:00Z"), "Sign-in ends today");
  assert.equal(at("2026-12-29T11:00:00Z"), "Sign in again");
});

test("an account says the first thing that is wrong with it", () => {
  assert.equal(accountState(a, c, now)[0], "good");
  assert.equal(accountState(a)[1], "Up to date");
  assert.equal(
    accountState({ ...a, status: "limited" }, { ...c, state: "signin" })[1],
    "Sign in again",
  );
  assert.equal(
    accountState({ ...a, status: "closed" }, c)[1],
    "Cannot run ads",
  );
  assert.equal(accountState({ ...a, listed: false }, c)[1], "No longer shared");
  assert.equal(accountState({ ...a, message: "x" }, c)[1], "Could not be read");
  assert.equal(accountState({ ...a, readAt: null }, c)[0], "unknown");
});

test("only people and groups without access can be added", () => {
  const found = [
    { kind: "group" as const, id: "1", name: "Growth" },
    { kind: "user" as const, id: "1", name: "ana" },
  ];
  const grants: Grant[] = [{ ...found[0], level: "viewer" }];
  assert.deepEqual(
    addable(found, grants).map((o) => o.label),
    ["ana"],
  );
  assert.equal(pickPerson(found, "user:1")?.name, "ana");
});

test("addresses carry the period and the new sign-in, and nothing else", () => {
  assert.equal(daysIn("#Advertising%20overview?days=30"), "30");
  assert.equal(daysIn("#Advertising%20overview?days=31"), "7");
  assert.equal(daysIn("#Other?days=30"), "7");
  assert.equal(connectedIn("#Advertising%20connections?connected=c1"), "c1");
  assert.equal(connectedIn("#Advertising%20connections"), "");
  assert.ok(isSignInAddress("https://accounts.google.com/o/oauth2/v2/auth"));
  assert.ok(!isSignInAddress("javascript:alert(1)"));
  assert.ok(!isSignInAddress("http://ads.example"));
});
