import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { shownZone } from "../../lib/datetime";
import { Timeline } from "./Schedules";

test("the Timeline names the timezone of its times", () => {
  const html = renderToStaticMarkup(<Timeline />);
  assert.ok(html.includes(`Times shown in ${shownZone()}.`), html);
});
