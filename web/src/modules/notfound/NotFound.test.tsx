import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { pageFromLocation, unknownHash } from "../../lib/workspaces";
import NotFound from "./NotFound";

const at = (hash: string) => {
  (globalThis as { location?: unknown }).location = { hash, search: "" };
};

test("an address that names no page is unknown; Overview stays underneath", () => {
  at("#No%20such%20page");
  assert.equal(unknownHash(), "#No%20such%20page");
  assert.equal(pageFromLocation(), "Overview");
  for (const known of [
    "",
    "#",
    "#Overview",
    "#Containers",
    "#settings/general",
  ]) {
    at(known);
    assert.equal(unknownHash(), null, known);
  }
  at("#%E0%A4%A"); // not valid percent-encoding
  assert.equal(unknownHash(), "#%E0%A4%A");
});

test("Page Not Found shows the address as text, with its next steps", () => {
  const out = renderToStaticMarkup(
    <NotFound
      path={'#<img src=x onerror="alert(1)">'}
      homeLabel="Go To Dashboard"
      onHome={() => {}}
    />,
  );
  assert.match(out, /<h3>Page Not Found<\/h3>/);
  assert.match(
    out,
    /<code class="not-found-path" title="#&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;">#&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;<\/code>/,
  );
  assert.doesNotMatch(out, /<img/);
  assert.match(out, /It may have moved, or the link may be mistyped\./);
  assert.match(
    out,
    /<button type="button" class="primary">Go To Dashboard<\/button><button type="button">Search<\/button>/,
  );
});
