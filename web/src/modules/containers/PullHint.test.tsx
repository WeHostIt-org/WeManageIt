import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { pageHash } from "../../lib/workspaces";
import { PullHint } from "./PullHint";

test("the pull hint says private images use the saved registry", () => {
  const html = renderToStaticMarkup(<PullHint />);
  assert.ok(html.includes("credentials saved for their registry"));
  assert.ok(html.includes(`href="${pageHash("Registries")}"`));
  assert.ok(!html.includes("not supported"));
});
