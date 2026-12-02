import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import {
  ConfirmView,
  createConfirmQueue,
  keepTabWithin,
  trapTab,
} from "./ConfirmDialog";
import { outsideBox } from "./ui";

const html = (el: React.ReactElement) => renderToStaticMarkup(el);
const flush = () => new Promise((r) => setTimeout(r, 0));

test("a confirmed question resolves true, a cancelled one false", async () => {
  const q = createConfirmQueue();
  const yes = q.ask({ title: "Remove Host “db-02”?", confirmLabel: "Remove" });
  assert.equal(q.current()?.title, "Remove Host “db-02”?");
  q.answer(true);
  assert.equal(await yes, true);
  assert.equal(q.current(), null);
  const no = q.ask({ title: "Stop Forwarding?", confirmLabel: "Stop" });
  // Cancel, Close, Escape and a backdrop click all answer false.
  q.answer(false);
  assert.equal(await no, false);
});

test("questions are shown one at a time, first asked first", async () => {
  const q = createConfirmQueue();
  const seen: string[] = [];
  q.subscribe(() => seen.push(q.current()?.title ?? "none"));
  const a = q.ask({ title: "A?", confirmLabel: "Do A" });
  const b = q.ask({ title: "B?", confirmLabel: "Do B" });
  assert.equal(q.current()?.title, "A?");
  q.answer(false);
  assert.equal(q.current()?.title, "B?");
  q.answer(true);
  await flush();
  assert.deepEqual([await a, await b], [false, true]);
  assert.deepEqual(seen, ["A?", "A?", "B?", "none"]);
  // Answering with nothing asked does nothing.
  q.answer(true);
  assert.equal(q.current(), null);
});

test("Tab and Shift+Tab wrap inside the dialog", () => {
  assert.equal(trapTab(0, 3, false), 1);
  assert.equal(trapTab(2, 3, false), 0);
  assert.equal(trapTab(0, 3, true), 2);
  assert.equal(trapTab(-1, 3, false), 0);
  assert.equal(trapTab(-1, 3, true), 2);
  assert.equal(trapTab(0, 0, false), -1);
});

test("keepTabWithin cycles focus inside a drawer and leaves other keys", () => {
  const focused: string[] = [];
  const el = (name: string) =>
    ({ focus: () => focused.push(name) }) as unknown as HTMLElement;
  const [close, overview, settings] = [
    el("Close navigation"),
    el("Overview"),
    el("Settings"),
  ];
  const root = {
    querySelectorAll: () => [close, overview, settings],
  } as unknown as ParentNode;
  const press = (key: string, shiftKey: boolean, active: HTMLElement) => {
    let prevented = false;
    keepTabWithin(
      root,
      { key, shiftKey, preventDefault: () => (prevented = true) },
      active,
    );
    return prevented;
  };
  // Tab on the last item goes back to the first, not out of the drawer.
  assert.equal(press("Tab", false, settings), true);
  // Shift+Tab on the first item goes to the last.
  assert.equal(press("Tab", true, close), true);
  assert.equal(press("Tab", false, overview), true);
  assert.deepEqual(focused, ["Close navigation", "Settings", "Settings"]);
  // Escape and other keys are left to their own handlers.
  assert.equal(press("Escape", false, settings), false);
  assert.equal(focused.length, 3);
});

test("a click outside the dialog's box is on the backdrop", () => {
  const box = { left: 10, right: 110, top: 10, bottom: 60 };
  assert.equal(outsideBox(box, 5, 30), true);
  assert.equal(outsideBox(box, 50, 70), true);
  assert.equal(outsideBox(box, 50, 30), false);
});

test("the dialog is a labelled, described alertdialog with named buttons", () => {
  const out = html(
    <ConfirmView
      title="Delete Rule “cpu-high”?"
      body="Its state and history are removed."
      confirmLabel="Delete Rule"
      danger
      onAnswer={() => {}}
    />,
  );
  assert.match(out, /<dialog class="modal" role="alertdialog"/);
  const labelled = out.match(/aria-labelledby="([^"]+)"/)?.[1];
  const described = out.match(/aria-describedby="([^"]+)"/)?.[1];
  assert.ok(labelled && described);
  assert.match(
    out,
    new RegExp(`<h2 id="${labelled}">Delete Rule “cpu-high”\\?</h2>`),
  );
  assert.match(
    out,
    new RegExp(`<p id="${described}" class="confirm-body">Its state`),
  );
  assert.match(
    out,
    /<button type="button">Cancel<\/button><button type="button" class="danger">Delete Rule<\/button>/,
  );
  // Without a body there is nothing to describe it; a safe action is primary.
  const plain = html(
    <ConfirmView
      title="Tick “api” on Every Monitor?"
      confirmLabel="Tick All"
      onAnswer={() => {}}
    />,
  );
  assert.doesNotMatch(plain, /aria-describedby|confirm-body/);
  assert.match(plain, /class="primary">Tick All</);
});
