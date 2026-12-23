import { assert, test } from "../observe/lib/testing";
import { renderToStaticMarkup } from "react-dom/server";
import { sampleText } from "./SampleData";
import { SupporterBadge } from "./Supporter";

test("the sample data card says what is going on", () => {
  const at = (state: string, unavailable = "") =>
    sampleText({ state, error: "", unavailable } as Parameters<
      typeof sampleText
    >[0]);
  const texts = ["off", "starting", "ready", "failed"].map((s) => at(s));
  assert.equal(new Set(texts).size, 4);
  assert.match(at("off", "Not with high availability"), /high availability/);
});

test("a supporter key shows a badge with a name, and its absence is no fault", () => {
  const key = {
    supporter: true,
    name: "Example <Games>",
    since: "2027-01-31",
    addedAt: null,
    available: true,
  };
  const html = renderToStaticMarkup(<SupporterBadge s={key} />);
  assert.match(html, /Supporter/);
  assert.match(html, /Example &lt;Games&gt;, since 2027-01-31/);
  assert.match(
    renderToStaticMarkup(<SupporterBadge s={{ ...key, supporter: false }} />),
    /has no supporter key/,
  );
  assert.match(
    renderToStaticMarkup(
      <SupporterBadge s={{ ...key, supporter: false, available: false }} />,
    ),
    /none can be added/,
  );
});
