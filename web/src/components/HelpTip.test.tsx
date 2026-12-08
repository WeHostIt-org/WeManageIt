import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { HelpTip, helpTips, popupKey, popupPlace } from "./HelpTip";

// The browser behaviour (placement beside the item, opening, focus, both
// Help modes) is covered in tests/help-tips.mjs.

test("the text renders in place as help, with its id and classes", () => {
  assert.equal(
    renderToStaticMarkup(
      <HelpTip id="h1" className="muted small" doc="audit">
        Explains it.
      </HelpTip>,
    ),
    '<p id="h1" class="help-text muted small">Explains it.</p>',
  );
  assert.equal(
    renderToStaticMarkup(<HelpTip as="small">Hint</HelpTip>),
    '<small class="help-text">Hint</small>',
  );
  // keep: the text is not help this time (a warning or data).
  assert.equal(
    renderToStaticMarkup(
      <HelpTip keep className="muted">
        Shown
      </HelpTip>,
    ),
    '<p class="muted">Shown</p>',
  );
});

test("one pop-up is open at a time", () => {
  const seen: (string | null)[] = [];
  const stop = helpTips.subscribe(() => seen.push(helpTips.current()));
  helpTips.open("a");
  helpTips.open("b");
  assert.equal(helpTips.current(), "b");
  // Closing one that is not open changes nothing.
  helpTips.close("a");
  assert.equal(helpTips.current(), "b");
  helpTips.close("b");
  assert.equal(helpTips.current(), null);
  stop();
  helpTips.open("c");
  assert.deepEqual(seen, ["a", "b", null]);
  helpTips.close();
  assert.equal(helpTips.current(), null);
});

test("the pop-up sits beside the ? and inside the viewport", () => {
  const pop = { width: 320, height: 120 };
  const wide = { width: 1440, height: 900 };
  // Room to the right: beside it, covering nothing below the label.
  assert.deepEqual(
    popupPlace({ left: 200, right: 218, top: 100, bottom: 118 }, pop, wide),
    { left: 224, top: 96 },
  );
  // No room to the right: above it.
  assert.deepEqual(
    popupPlace({ left: 1300, right: 1318, top: 400, bottom: 418 }, pop, wide),
    { left: 1112, top: 274 },
  );
  // Near the top of a phone: below it, pulled inside 320px.
  const phone = { width: 320, height: 640 },
    small = { width: 304, height: 120 };
  assert.deepEqual(
    popupPlace({ left: 290, right: 308, top: 20, bottom: 38 }, small, phone),
    { left: 8, top: 44 },
  );
  // Under the top bar of a phone: below the "?", not over the bar, when
  // there is room below.
  const barred = { width: 390, height: 800, top: 120 },
    tall = { width: 374, height: 160 };
  assert.deepEqual(
    popupPlace({ left: 300, right: 318, top: 290, bottom: 308 }, tall, barred),
    { left: 8, top: 314 },
  );
  // Room above below the bar: above, as before.
  assert.deepEqual(
    popupPlace({ left: 300, right: 318, top: 400, bottom: 418 }, tall, barred),
    { left: 8, top: 234 },
  );
  // Never off the bottom.
  assert.deepEqual(
    popupPlace({ left: 10, right: 28, top: 60, bottom: 630 }, small, phone),
    { left: 8, top: 512 },
  );
});

test("keys in the pop-up: Escape closes, Tab moves on, Shift+Tab goes back", () => {
  assert.equal(popupKey("Escape", false, false, false), "close");
  assert.equal(popupKey("Tab", false, false, true), "leave");
  assert.equal(popupKey("Tab", false, true, false), null);
  assert.equal(popupKey("Tab", true, true, false), "back");
  assert.equal(popupKey("Tab", true, false, true), null);
  assert.equal(popupKey("Enter", false, true, true), null);
});
