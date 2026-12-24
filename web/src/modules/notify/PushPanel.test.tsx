import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import type { PushDevice, PushState, PushSupport } from "../../lib/push";
import { categories, categoryOf, validType } from "./myModel";
import { PushDevices } from "./PushPanel";

const device: PushDevice = {
  id: "d1",
  name: "Firefox on Android",
  fingerprint: "aa",
  detail: false,
  createdAt: "2026-01-01T00:00:00Z",
  lastSeenAt: "2026-01-01T00:00:00Z",
  lastSentAt: null,
  lastResult: "",
  expiresAt: null,
};

function show(
  state: PushState | null,
  here = "",
  support: PushSupport = "ready",
) {
  return renderToStaticMarkup(
    <PushDevices
      state={state}
      here={here}
      support={support}
      notice=""
      error=""
      onTurnOn={async () => {}}
      onTest={async () => {}}
      onDetail={() => {}}
      onRemove={() => {}}
    />,
  );
}
const state = (devices: PushDevice[], enabled = true): PushState => ({
  enabled,
  publicKey: "k",
  devices,
  maxDevices: 10,
});

test("push is offered only where it can be turned on", () => {
  assert.match(show(state([])), /Turn On in This Browser/);
  // Already on here.
  const on = show(state([device]), "aa");
  assert.doesNotMatch(on, /Turn On in This Browser/);
  assert.match(on, /This Browser</);
  // On another device only.
  assert.match(show(state([device]), "bb"), /Turn On in This Browser/);
  const phone = show(state([]), "", "install");
  assert.doesNotMatch(phone, /Turn On in This Browser/);
  assert.match(phone, /Home Screen/);
  const off = show(state([], false));
  assert.doesNotMatch(off, /Turn On in This Browser/);
  assert.match(off, /turned off by an administrator/);
});

test("each device's controls are named, and a failure shows", () => {
  const out = show(state([{ ...device, lastResult: "503" }]));
  for (const label of [
    "Test Firefox on Android",
    "Turn off push on Firefox on Android",
    "Show details on Firefox on Android",
  ])
    assert.match(out, new RegExp(`aria-label="${label}"`));
  assert.match(out, /503/);
});

test("categories are rows of the preference table", () => {
  for (const c of categories) {
    assert.equal(validType(c.eventType, []), "");
    assert.equal(categoryOf(c.eventType), c.label);
  }
  assert.equal(categoryOf("gitlab.*"), "");
});
