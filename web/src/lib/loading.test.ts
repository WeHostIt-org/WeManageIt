import { assert, test } from "../modules/observe/lib/testing";
import {
  ACTION_WINDOW,
  HANDOFF,
  beginForeground,
  holdButton,
  ignoresClick,
  inBackground,
  isForeground,
  markUserAction,
  pendingCount,
  resetLoadingForTests,
  setClickedForTests,
  setMaxHoldForTests,
  subscribePending,
  trackRequest,
} from "./loading";

let t = 0;
const clock = () => t;

// A stand-in for an HTMLButtonElement: what holdButton reads and touches.
// open lists the page's open dialogs; skip makes it a button that never
// shows busy (a tab, a toggle).
const open: unknown[] = [];
function fakeButton({
  skip = false,
  text = "Save",
  dialog = null as unknown,
} = {}) {
  const attrs = new Map<string, string>();
  return {
    offsetWidth: 120,
    textContent: text,
    isConnected: true,
    style: { minWidth: "" },
    querySelector: () => null,
    ownerDocument: { querySelectorAll: () => open },
    matches: () => skip,
    closest: (s: string) => (s === "dialog" ? dialog : null),
    hasAttribute: (n: string) => attrs.has(n),
    getAttribute: (n: string) => attrs.get(n) ?? null,
    setAttribute: (n: string, v: string) => void attrs.set(n, v),
    removeAttribute: (n: string) => void attrs.delete(n),
  } as unknown as HTMLButtonElement;
}
const tick = (ms = 0) => new Promise((r) => setTimeout(r, ms));
/** until waits for something that follows several timers, each of which a
 * busy machine may run late; the assertion after it says what is wrong. */
async function until(done: () => boolean, ms = 5000) {
  const end = Date.now() + ms;
  while (!done() && Date.now() < end) await tick(10);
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

test("a click's requests hold its button busy, through the handler's next step", async () => {
  t = 0;
  resetLoadingForTests(clock);
  const button = fakeButton();
  setClickedForTests(button);
  const first = trackRequest();
  setClickedForTests(null);
  await tick();
  assert.equal(button.getAttribute("aria-busy"), "true");
  assert.equal(button.style.minWidth, "120px", "never narrower than at rest");
  assert.equal(button.getAttribute("data-auto-busy"), "label");
  // await a; await b: b starts after a answered, with no click.
  first();
  const second = trackRequest();
  await tick(HANDOFF + 20);
  assert.equal(button.getAttribute("aria-busy"), "true", "still working");
  second();
  await tick(HANDOFF + 20);
  assert.equal(button.getAttribute("aria-busy"), null);
  assert.equal(button.style.minWidth, "");
});

test("a busy button takes a click again as soon as its request answers", async () => {
  t = 0;
  resetLoadingForTests(clock);
  const button = fakeButton();
  setClickedForTests(button);
  const end = trackRequest();
  setClickedForTests(null);
  await tick();
  assert.equal(ignoresClick(button), true, "in flight");
  end();
  // The spinner stays for HANDOFF, but a retry is not swallowed.
  assert.equal(button.getAttribute("aria-busy"), "true");
  assert.equal(ignoresClick(button), false);
  await tick(HANDOFF + 20);
  assert.equal(ignoresClick(button), false);
});

test("a second button's click never marks the first", async () => {
  resetLoadingForTests(clock);
  const a = fakeButton(),
    b = fakeButton();
  setClickedForTests(a);
  const endA = trackRequest();
  setClickedForTests(b);
  const endB = trackRequest();
  setClickedForTests(null);
  await tick();
  endA();
  await tick(HANDOFF + 20);
  assert.equal(a.getAttribute("aria-busy"), null);
  assert.equal(b.getAttribute("aria-busy"), "true");
  endB();
  await tick(HANDOFF + 20);
});

test("tabs, toggles, icon-only and shared Buttons are never marked", async () => {
  resetLoadingForTests(clock);
  for (const button of [
    fakeButton({ skip: true }),
    fakeButton({ text: " " }),
  ]) {
    setClickedForTests(button);
    const end = trackRequest();
    await tick();
    assert.equal(button.getAttribute("aria-busy"), null);
    end();
  }
  setClickedForTests(null);
});

test("a button that opened a dialog is not marked by the dialog's loading", async () => {
  resetLoadingForTests(clock);
  const opener = fakeButton();
  setClickedForTests(opener);
  const end = trackRequest();
  setClickedForTests(null);
  open.push({}); // the dialog opens in the same click
  await tick();
  assert.equal(opener.getAttribute("aria-busy"), null);
  // Nor its later requests.
  const later = trackRequest();
  await tick();
  assert.equal(opener.getAttribute("aria-busy"), null);
  // A button inside the top dialog is marked.
  const save = fakeButton({ dialog: open[0] });
  setClickedForTests(save);
  const saving = trackRequest();
  setClickedForTests(null);
  await tick();
  assert.equal(save.getAttribute("aria-busy"), "true");
  for (const f of [end, later, saving]) f();
  open.pop();
  await tick(HANDOFF + 20);
});

test("a request that never answers lets the button and the bar go", async () => {
  t = 0;
  resetLoadingForTests(clock);
  setMaxHoldForTests(50);
  const button = fakeButton();
  setClickedForTests(button);
  trackRequest();
  setClickedForTests(null);
  await tick();
  assert.equal(pendingCount(), 1);
  assert.equal(button.getAttribute("aria-busy"), "true");
  // The request's limit passes, and then the button's HANDOFF.
  await until(() => button.getAttribute("aria-busy") === null);
  assert.equal(pendingCount(), 0);
  assert.equal(button.getAttribute("aria-busy"), null);
  setMaxHoldForTests(30_000);
});

test("background work does not mark the clicked button", async () => {
  resetLoadingForTests(clock);
  const plain = fakeButton();
  setClickedForTests(plain);
  const end = inBackground(() => trackRequest());
  setClickedForTests(null);
  await tick();
  assert.equal(plain.getAttribute("aria-busy"), null);
  end();
  holdButton(plain)();
  await tick(HANDOFF + 20);
});
