import { assert, test } from "../modules/observe/lib/testing";
import {
  ACTION_WINDOW,
  beginForeground,
  holdButton,
  inBackground,
  isForeground,
  markUserAction,
  pendingCount,
  resetLoadingForTests,
  setClickedForTests,
  subscribePending,
  trackRequest,
} from "./loading";

let t = 0;
const clock = () => t;

// A stand-in for an HTMLButtonElement: the attributes and style holdButton
// touches.
function fakeButton(managed = false) {
  const attrs = new Map<string, string>();
  if (managed) attrs.set("data-busy-control", "");
  return {
    offsetWidth: 120,
    style: { minWidth: "" },
    hasAttribute: (n: string) => attrs.has(n),
    getAttribute: (n: string) => attrs.get(n) ?? null,
    setAttribute: (n: string, v: string) => void attrs.set(n, v),
    removeAttribute: (n: string) => void attrs.delete(n),
  } as unknown as HTMLButtonElement;
}

test("foreground jobs count up and down, and ending twice is harmless", () => {
  resetLoadingForTests(clock);
  let calls = 0;
  const stop = subscribePending(() => calls++);
  const a = beginForeground(),
    b = beginForeground();
  assert.equal(pendingCount(), 2);
  a();
  a();
  assert.equal(pendingCount(), 1);
  b();
  assert.equal(pendingCount(), 0);
  assert.equal(calls, 4);
  stop();
});

test("a request soon after a user action is foreground; a later poll is not", () => {
  t = 0;
  resetLoadingForTests(clock);
  // The first page load counts as an action.
  assert.ok(isForeground());
  t = ACTION_WINDOW + 1;
  assert.ok(!isForeground(), "a timer's poll away from any action");
  markUserAction();
  t += 200;
  const end = trackRequest();
  assert.equal(pendingCount(), 1);
  // A follow-up request while the first is pending counts too.
  t += ACTION_WINDOW * 3;
  assert.ok(isForeground());
  end();
  assert.equal(pendingCount(), 0);
  assert.ok(!isForeground());
});

test("live-update refreshes run in the background: no top bar", () => {
  t = 0;
  resetLoadingForTests(clock);
  markUserAction();
  const end = inBackground(() => trackRequest());
  assert.equal(pendingCount(), 0);
  end();
  assert.ok(isForeground(), "the scope ends with the call");
});

test("a request started by a click holds that button busy until it settles", () => {
  t = 0;
  resetLoadingForTests(clock);
  const button = fakeButton();
  setClickedForTests(button);
  const first = trackRequest(),
    second = trackRequest();
  setClickedForTests(null);
  assert.equal(button.getAttribute("aria-busy"), "true");
  assert.ok(button.hasAttribute("data-auto-busy"));
  assert.equal(button.style.minWidth, "120px");
  first();
  assert.equal(button.getAttribute("aria-busy"), "true", "one still runs");
  second();
  assert.equal(button.getAttribute("aria-busy"), null);
  assert.equal(button.style.minWidth, "");
});

test("the shared Button and background work are not marked by the client", () => {
  resetLoadingForTests(clock);
  const managed = fakeButton(true);
  holdButton(managed)();
  setClickedForTests(managed);
  trackRequest();
  assert.equal(managed.getAttribute("aria-busy"), null);
  const plain = fakeButton();
  setClickedForTests(plain);
  inBackground(() => trackRequest());
  assert.equal(plain.getAttribute("aria-busy"), null);
  setClickedForTests(null);
});
