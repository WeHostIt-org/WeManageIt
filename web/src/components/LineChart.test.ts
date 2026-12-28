import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import LineChart, { axisNumber, sampleAt, yAxisLeft } from "./LineChart";

test("short y labels keep the usual 40 px margin", () => {
  assert.equal(yAxisLeft(["0", "25", "50", "75", "100"]), 40);
  assert.equal(yAxisLeft(["1.2K", "2.4K"]), 40);
  assert.equal(yAxisLeft([]), 40);
});

test("wide y labels widen the margin so none is clipped", () => {
  const labels = ["123,457", "1,234,568"];
  const left = yAxisLeft(labels);
  // The label ends 6 px before the plot and must start inside the drawing.
  const widest = Math.max(...labels.map((l) => l.length * 6.6));
  assert.ok(left - 6 - widest >= 2, `margin ${left} is too narrow`);
  assert.ok(left > 40);
});

const points = (values: number[]) =>
  values.map((value, i) => ({ at: Date.UTC(2026, 0, 1, 0, i), value }));

const xOfFirstLabel = (svg: string) =>
  Number(/class="chart-axis" x="([\d.]+)"/.exec(svg)?.[1]);

test("existing callers draw as before", () => {
  const html = renderToStaticMarkup(
    createElement(LineChart, {
      series: [{ label: "CPU", points: points([10, 20, 30]) }],
      label: "CPU",
    }),
  );
  // max 100: labels 0 to 100 fit, so the axis labels end at 40 - 6.
  assert.equal(xOfFirstLabel(html), 34);
});

test("every y label starts inside the drawing", () => {
  for (const values of [
    [1_234_567_890, 2_345_678_901],
    [0.5, 0.25],
    [99_999, 12],
  ]) {
    const html = renderToStaticMarkup(
      createElement(LineChart, {
        series: [{ label: "Value", points: points(values) }],
        label: "Value",
        max: 0,
        unit: "",
      }),
    );
    const labels = [
      ...html.matchAll(
        /class="chart-axis" x="([\d.]+)" y="[\d.-]+" text-anchor="end">([^<]*)</g,
      ),
    ];
    assert.ok(labels.length > 0, "no y labels found");
    for (const [, x, text] of labels)
      assert.ok(
        Number(x) - text.length * 6.6 >= 2,
        `"${text}" at ${x} would be clipped`,
      );
  }
  assert.equal(axisNumber(1500), "1.5K");
});

test("the tooltip reads the nearest sample and never fills a gap", () => {
  const at = (minute: number) => Date.UTC(2026, 0, 1, 0, minute);
  const p = points([10, 20, 30, 40]);
  assert.equal(sampleAt(p, at(1)), 20);
  assert.equal(sampleAt(p, at(1) + 20_000), 20);
  assert.equal(
    sampleAt([{ ...p[0], value: null }, ...p.slice(1)], at(0)),
    null,
  );
  // A series that ended earlier has no value there.
  assert.equal(sampleAt(p, at(30)), null);
  assert.equal(sampleAt([], at(1)), null);
});
