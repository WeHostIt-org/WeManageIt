import { assert, test } from "../observe/lib/testing";
import { chromeOf, nextStop, playlistOf, withoutKiosk } from "./chrome";
import { annotationsForPanel } from "./panels";
import {
  customFormat,
  getValueFormat,
  setCustomUnits,
} from "../observe/lib/units";
import { paletteProblem } from "./DashboardLook";
import { argumentList, fillArguments } from "./PanelActions";

test("kiosk and hidden controls come from the link", () => {
  const c = chromeOf(
    new URLSearchParams(
      "kiosk&_dash.hideTimePicker=true&_dash.hideVariables=0",
    ),
  );
  assert.equal(c.kiosk, true);
  assert.equal(c.hideTimePicker, true);
  assert.equal(c.hideVariables, false);
  assert.equal(chromeOf(new URLSearchParams("kiosk=false")).kiosk, false);
  assert.equal(
    withoutKiosk(new URLSearchParams("kiosk&from=now-1h")).toString(),
    "from=now-1h",
  );
});

test("a playlist plays in order and wraps round", () => {
  assert.deepEqual(playlistOf(new URLSearchParams("playlist=abc&pi=2")), {
    uid: "abc",
    index: 2,
  });
  assert.equal(playlistOf(new URLSearchParams("playlist=a%3Cb")), null);
  assert.equal(nextStop(2, 3), 0);
  assert.equal(nextStop(0, 3, -1), 2);
});

test("custom units scale with steps and run no code", () => {
  const f = customFormat({
    id: "req",
    suffix: " req",
    steps: [{ factor: 1000, symbol: "k" }],
    decimals: 1,
  });
  assert.equal(f(2500).text, "2.5");
  assert.equal(f(2500).suffix, "k req");
  setCustomUnits([{ id: "eur", prefix: "€", factor: 0.01, decimals: 2 }]);
  assert.equal(getValueFormat("custom:eur")(1234).text, "12.34");
  assert.equal(getValueFormat("custom:eur")(1234).prefix, "€");
  setCustomUnits(null);
  assert.notEqual(getValueFormat("custom:eur")(1).text, "0.01");
});

test("annotation queries show only on the panels they name, or skip them", () => {
  const list = [
    { id: 1, time: 1, text: "a", source: "Deploys" },
    { id: 2, time: 2, text: "b", source: "Other" },
  ] as unknown as Parameters<typeof annotationsForPanel>[0];
  const only = [{ name: "Deploys", filter: { ids: ["p1"] } }];
  assert.equal(annotationsForPanel(list, only, "p1").length, 2);
  assert.equal(annotationsForPanel(list, only, "p2").length, 1);
  const skip = [{ name: "Deploys", filter: { exclude: true, ids: [1] } }];
  assert.equal(annotationsForPanel(list, skip, "1").length, 1);
  assert.equal(annotationsForPanel(list, [], "1").length, 2);
});

test("palette colours must be readable on the panel", () => {
  assert.notEqual(paletteProblem("url(x)", NaN), "");
  assert.notEqual(paletteProblem("#ffff00", 1.1), "");
  assert.equal(paletteProblem("blue", 4.2), "");
});

test("an Action button's confirmation lists exactly what is sent", () => {
  const fill = (s: string) => s.replace("${server}", "db-prod-1");
  const sent = fillArguments(
    { host: "${server}", force: true, opts: { n: 2 } },
    fill,
  );
  assert.deepEqual(sent, { host: "db-prod-1", force: true, opts: { n: 2 } });
  assert.deepEqual(argumentList(sent), [
    ["force", "true"],
    ["host", "db-prod-1"],
    ["opts", '{"n":2}'],
  ]);
  assert.deepEqual(argumentList({}), []);
});
