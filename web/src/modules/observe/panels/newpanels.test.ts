import { renderToStaticMarkup } from "react-dom/server";
import { createElement } from "react";
import { assert, test } from "../lib/testing";
import type { Frame } from "../lib/frames";
import { candles } from "./Candlestick";
import { xySeries } from "./XYChart";
import { trendModel } from "./Trend";
import CanvasPanel, { elementText, flatten } from "./Canvas";
import { frameLeft, frameMessage } from "./Custom";
import { percentChange } from "./Stat";
import { gradientFill, panelZone } from "./TimeSeries";
import { extent, nearestIndex, thin } from "./svgPlot";
import { optionCatalog, optionPaths } from "./optionsCatalog";
import { panelTypes, suggestPanels } from "./registry";

const ohlc: Frame = {
  fields: [
    { name: "time", type: "time", values: [1000, 2000, 3000] },
    { name: "open", type: "number", values: [10, 12, 11] },
    { name: "high", type: "number", values: [13, 14, 12] },
    { name: "low", type: "number", values: [9, 11, 10] },
    { name: "close", type: "number", values: [12, 11, 11] },
    { name: "volume", type: "number", values: [100, 200, 50] },
  ],
};

test("candles read OHLC fields and say which way each moved", () => {
  const { list, fields } = candles([ohlc], {});
  assert.equal(list.length, 3);
  assert.deepEqual(
    list.map((c) => c.dir),
    ["up", "down", "flat"],
  );
  assert.equal(fields.volume?.name, "volume");
  // close-close compares with the previous close.
  const cc = candles([ohlc], { colorStrategy: "close-close" }).list;
  assert.deepEqual(
    cc.map((c) => c.dir),
    ["flat", "down", "flat"],
  );
  // Named fields win over the guessed ones.
  const named = candles([ohlc], { fields: { close: "open" } });
  assert.equal(named.fields.close?.name, "open");
  assert.equal(suggestPanels([ohlc])[0].type, "candlestick");
});

test("XY series pair the first number field with the rest", () => {
  const f: Frame = {
    fields: [
      { name: "x", type: "number", values: [3, 1, 2] },
      { name: "a", type: "number", values: [30, 10, null] },
      { name: "b", type: "number", values: [1, 2, 3] },
    ],
  };
  const s = xySeries([f], {});
  assert.equal(s.length, 2);
  assert.deepEqual(
    s[0].points.map((p) => p.x),
    [1, 3],
  );
  assert.notEqual(s[0].shape, s[1].shape);
  const manual = xySeries([f], {
    mapping: "manual",
    series: [
      { x: { matcher: { options: "b" } }, y: { matcher: { options: "a" } } },
    ],
  });
  assert.equal(manual.length, 1);
  assert.equal(manual[0].x.name, "b");
});

test("trend sorts by its x field and notes unsorted input", () => {
  const f: Frame = {
    fields: [
      { name: "distance", type: "number", values: [0, 20, 10] },
      { name: "speed", type: "number", values: [1, 3, 2] },
    ],
  };
  const m = trendModel([f], {})!;
  assert.deepEqual(m.xs, [0, 10, 20]);
  assert.deepEqual(m.series[0].values, [1, 2, 3]);
  assert.equal(m.ascending, false);
  assert.equal(trendModel([{ fields: [] }], {}), null);
});

test("canvas elements flatten frames and have text equivalents", () => {
  const els = flatten([
    {
      type: "text",
      config: { text: { fixed: "Hello" } },
      placement: { left: 5, top: 5 },
    },
    {
      type: "frame",
      placement: { left: 100, top: 50 },
      elements: [
        {
          type: "metric-value",
          config: { text: { field: "close" } },
          placement: { left: 10, top: 10 },
        },
      ],
    },
  ]);
  assert.equal(els.length, 2);
  assert.deepEqual(els[1].placement, { left: 110, top: 60 });
  assert.equal(elementText(els[0], []).text, "Hello");
  assert.equal(elementText(els[1], [ohlc]).text, "11");
  const html = renderToStaticMarkup(
    createElement(CanvasPanel, {
      frames: [ohlc],
      options: {
        root: {
          elements: [
            {
              type: "button",
              name: "Docs",
              links: [{ url: "javascript:alert(1)" }],
            },
            {
              type: "button",
              name: "Runbook",
              links: [{ url: "/docs/runbook" }],
            },
          ],
        },
      },
      fieldConfig: { defaults: {}, overrides: [] },
      width: 400,
      height: 300,
      timeRange: { from: 0, to: 1 },
      title: "Canvas",
    }),
  );
  assert.doesNotMatch(html, /javascript:/);
  assert.match(html, /href="\/docs\/runbook"/);
  assert.match(html, /Canvas: 2 elements\. Docs: Docs\. Runbook: Runbook\./);
});

test("custom panel frame messages are checked and clamped", () => {
  assert.deepEqual(frameMessage({ type: "size", height: 99999 }), {
    type: "size",
    height: 2000,
  });
  assert.deepEqual(frameMessage({ type: "size", height: 1 }), {
    type: "size",
    height: 40,
  });
  assert.equal(
    frameMessage({ type: "navigate", url: "https://example.com" }),
    null,
  );
  assert.equal(frameMessage("hello"), null);
  assert.equal(
    frameMessage({ type: "summary", text: "x".repeat(5000) })!.type,
    "summary",
  );
  assert.equal(
    (
      frameMessage({ type: "summary", text: "x".repeat(5000) }) as {
        text: string;
      }
    ).text.length,
    2000,
  );
});

test("stat percent change, panel zone and gradient fill", () => {
  assert.equal(percentChange([10, null, 15]), 50);
  assert.equal(percentChange([0, 5]), null);
  assert.equal(percentChange([5]), null);
  assert.equal(panelZone(["", "UTC"]), "UTC");
  assert.equal(panelZone(["dashboard"]), undefined);
  assert.equal(panelZone(undefined), undefined);
  assert.equal(typeof gradientFill("none", "#000000", 0.5), "string");
  assert.equal(typeof gradientFill("opacity", "#000000", 0.5), "function");
});

test("svg plot helpers", () => {
  assert.deepEqual(extent([3, null, 1, Infinity]), [1, 3]);
  assert.deepEqual(extent([2, 2]), [1, 3]);
  assert.equal(nearestIndex([0, 10, 20], 14), 1);
  assert.equal(nearestIndex([0, 10, 20], 16), 2);
  assert.equal(thin([1, 2, 3, 4], 2).length, 2);
});

test("every registry default is listed in the options catalog", () => {
  for (const [type, cat] of Object.entries(optionCatalog)) {
    const info = panelTypes[type];
    assert.ok(info, `${type} is in the registry`);
    const listed = new Set([...cat.options]);
    for (const p of optionPaths(info.defaults.options))
      assert.ok(
        listed.has(p) || [...listed].some((l) => p.startsWith(l + ".")),
        `${type} option ${p} is listed`,
      );
    const custom = new Set(cat.custom);
    for (const p of optionPaths(
      info.defaults.fieldConfig.defaults.custom ?? {},
    ))
      assert.ok(
        custom.has(p) || [...custom].some((l) => p.startsWith(l + ".")),
        `${type} custom ${p} is listed`,
      );
  }
});

test("new panels stay inside the 50k-point budget", () => {
  const n = 50_000;
  const seq = (f: (i: number) => number) =>
    Array.from({ length: n }, (_, i) => f(i));
  const big: Frame = {
    fields: [
      { name: "time", type: "time", values: seq((i) => 1000 * i) },
      {
        name: "open",
        type: "number",
        values: seq((i) => 100 + Math.sin(i / 50)),
      },
      {
        name: "high",
        type: "number",
        values: seq((i) => 102 + Math.sin(i / 50)),
      },
      {
        name: "low",
        type: "number",
        values: seq((i) => 98 + Math.sin(i / 50)),
      },
      {
        name: "close",
        type: "number",
        values: seq((i) => 100 + Math.cos(i / 50)),
      },
    ],
  };
  // The budget is the panel's own cost, so each panel is timed as the best
  // of a few runs: a single wall-clock sample on a shared CI runner also
  // measures the JIT warming up, garbage collection and other jobs.
  const best = (f: () => unknown) => {
    let min = Infinity;
    for (let r = 0; r < 5; r++) {
      const t = performance.now();
      f();
      min = Math.min(min, performance.now() - t);
    }
    return min;
  };
  const candle = best(() => candles([big], {}));
  const xy = best(() => xySeries([big], { mapping: "auto" }, false));
  const trend = best(() => trendModel([big], {}));
  console.log(
    `budget: candlestick ${candle.toFixed(1)} ms, xy ${xy.toFixed(1)} ms, trend ${trend.toFixed(1)} ms for ${n} rows`,
  );
  assert.ok(candle < 250 && xy < 250 && trend < 250);
});

test("a custom panel's frame that loads another page gets no more data", () => {
  assert.equal(frameLeft(0), false);
  assert.equal(frameLeft(1), false);
  assert.equal(frameLeft(2), true);
});
