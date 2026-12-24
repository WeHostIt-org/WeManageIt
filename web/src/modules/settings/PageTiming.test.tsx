import { assert, test } from "../observe/lib/testing";
import { renderToStaticMarkup } from "react-dom/server";
import { PageTiming } from "./Performance";

const store = (value: string | null) =>
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: { getItem: () => value, setItem() {}, removeItem() {} },
  });

test("the Performance card shows each page's percentiles for both visits", () => {
  store(
    JSON.stringify({ Alerts: { first: [800, 1200, 1500], repeat: [40, 90] } }),
  );
  const html = renderToStaticMarkup(<PageTiming />);
  assert.match(html, /<th scope="row">Alerts<\/th>/);
  assert.match(
    html,
    /<td>3<\/td><td>1\.2 s<\/td><td>1\.5 s<\/td><td>2<\/td><td>40 ms<\/td><td>90 ms<\/td>/,
  );
});

test("the card says so when nothing was measured", () => {
  store(null);
  assert.match(renderToStaticMarkup(<PageTiming />), /No pages measured yet/);
});
