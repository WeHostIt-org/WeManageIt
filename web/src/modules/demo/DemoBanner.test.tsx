import { assert, test } from "../observe/lib/testing";
import { renderToStaticMarkup } from "react-dom/server";
import { DemoBanner, demoText } from "./DemoBanner";

test("the banner says it is a demo, when it starts afresh and where to go", () => {
  const html = renderToStaticMarkup(
    <DemoBanner
      demo={{
        resetsAt: new Date(Date.now() + 3600e3).toISOString(),
        link: "https://example.com/get",
      }}
    />,
  );
  assert.match(html, /read-only demo/);
  assert.match(html, /starts afresh at/);
  assert.match(html, /Take The Tour/);
  assert.match(html, /href="https:\/\/example\.com\/get"/);
});

test("sample data has a way out and no demo link", () => {
  const html = renderToStaticMarkup(
    <DemoBanner demo={{ sandbox: true, link: "https://example.com" }} />,
  );
  assert.match(html, /This is sample data/);
  assert.match(html, /Take The Tour/);
  assert.match(html, /href="\/sample-data\/leave"/);
  assert.doesNotMatch(html, /example\.com/);
});

test("a reset time that has passed is not shown, and other Cores show nothing", () => {
  assert.doesNotMatch(demoText({ resetsAt: "2020-01-01T00:00:00Z" }), /afresh/);
  assert.equal(renderToStaticMarkup(<DemoBanner demo={null} />), "");
});
