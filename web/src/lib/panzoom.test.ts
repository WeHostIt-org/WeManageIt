import { assert, test } from "../modules/observe/lib/testing";
import { fitView, keepInView, svgSize, zoomAt } from "./panzoom";

const box = { width: 1000, height: 600 };

test("a picture fits its box, in the middle", () => {
  const v = fitView({ width: 2000, height: 100 }, box, 2, 0);
  assert.deepEqual(v, { zoom: 0.5, x: 0, y: 275 });
  // A small one grows, but not to a blur of a few shapes.
  assert.equal(fitView({ width: 10, height: 10 }, box).zoom, 2);
});

test("zooming keeps the point under the pointer", () => {
  const v = { zoom: 1, x: 100, y: 50 };
  const at = { x: 300, y: 250 };
  const z = zoomAt(v, 2, at);
  assert.equal(z.zoom, 2);
  assert.equal((at.x - z.x) / z.zoom, (at.x - v.x) / v.zoom);
  assert.equal((at.y - z.y) / z.zoom, (at.y - v.y) / v.zoom);
  // At the limit nothing moves.
  const most = zoomAt({ zoom: 8, x: 5, y: 6 }, 2, at);
  assert.deepEqual(most, { zoom: 8, x: 5, y: 6 });
});

test("a picture cannot be moved out of sight", () => {
  const size = { width: 400, height: 300 };
  const v = keepInView({ zoom: 1, x: -5000, y: 5000 }, size, box);
  assert.deepEqual(v, { zoom: 1, x: 48 - 400, y: 600 - 48 });
});

test("an SVG's size comes from its viewBox", () => {
  const src = (svg: string) =>
    "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svg);
  assert.deepEqual(
    svgSize(
      src('<svg id="a" width="100%" viewBox="0 -5 640.5 200"><g/></svg>'),
    ),
    { width: 640.5, height: 200 },
  );
  assert.equal(svgSize(src("<svg><g/></svg>")), null);
  assert.equal(svgSize("data:image/png;base64,AAAA"), null);
  assert.equal(svgSize("data:image/svg+xml,%"), null);
});
