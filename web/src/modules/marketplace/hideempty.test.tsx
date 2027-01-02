// A panel that hides itself when empty says that it is loading first: a slow
// service would otherwise look like one that knows nothing.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { ViewBlocks } from "./Blocks";

test("a panel that hides when empty starts with a loading line", () => {
  const html = renderToStaticMarkup(
    <ViewBlocks
      hideEmpty
      title="Example Roles"
      load={() => new Promise(() => {})}
      run={async () => null}
    />,
  );
  assert(html.includes('role="status"'), html);
  assert(html.includes("Loading Example Roles…"), html);
});
