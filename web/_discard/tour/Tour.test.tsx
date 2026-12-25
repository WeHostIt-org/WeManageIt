import { assert, test } from "../observe/lib/testing";
import { renderToStaticMarkup } from "react-dom/server";
import { pageAreas } from "../../lib/workspaces";
import { offerTour, tourOffered } from "../../lib/tour";
import { DemoBanner } from "../demo/DemoBanner";
import { stepsFor, tourSteps } from "./steps";
import { TourPanel } from "./Tour";

test("every step opens a page that exists, and only pages the person has", () => {
  for (const s of tourSteps) assert.ok(s.page in pageAreas, s.page);
  assert.deepEqual(
    stepsFor(["Alerts", "Servers"]).map((s) => s.page),
    ["Servers", "Alerts"],
  );
  assert.deepEqual(stepsFor([]), []);
});

test("a step names itself, says where it is and can always be left", () => {
  const at = (n: number) =>
    renderToStaticMarkup(
      <TourPanel step={tourSteps[n]} at={n} count={3} onMove={() => {}} />,
    );
  assert.match(at(0), /role="dialog"[^>]*aria-labelledby="tour-title"/);
  assert.match(at(0), /Step 1 of 3/);
  assert.match(at(0), /Next/);
  assert.match(at(0), /Leave Tour/);
  assert.doesNotMatch(at(0), />Back</);
  assert.match(at(2), /Finish/);
  assert.match(at(2), />Back</);
});

test("nothing offers the tour unless Core turned it on", () => {
  const banner = () =>
    renderToStaticMarkup(<DemoBanner demo={{ sandbox: true }} />);
  assert.equal(tourOffered(), false);
  assert.doesNotMatch(banner(), /Take The Tour/);
  offerTour(true);
  assert.match(banner(), /Take The Tour/);
  offerTour(false);
  assert.doesNotMatch(banner(), /Take The Tour/);
});
