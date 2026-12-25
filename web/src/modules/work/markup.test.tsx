import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { DocsMarkdown } from "../docs/render";
import { docsLink, issueView } from "./markdownEdit";

// Descriptions and comments come from people, customers, email and imports.
test("markup in an issue's text is shown as text", () => {
  const html = renderToStaticMarkup(
    <DocsMarkdown
      view={issueView}
      source={[
        "<script>alert(1)</script>",
        "<img src=x onerror=alert(2)>",
        "[go](javascript:alert(3)) [data](data:text/html,x) [far](//example.com/x)",
        "![pixel](https://example.com/p.png)",
        "[ok](https://example.com/a) [mail](mailto:a@example.com) [page](#docs/ops/x)",
      ].join("\n\n")}
    />,
  );
  for (const bad of [
    "<script",
    "<img",
    'href="javascript',
    'href="data',
    'href="//',
  ])
    assert.equal(html.includes(bad), false, bad + " in " + html);
  for (const good of [
    'href="https://example.com/a"',
    'href="mailto:a@example.com"',
    'href="#docs/ops/x"',
  ])
    assert.equal(html.includes(good), true, good + " in " + html);
});

test("a postmortem links to Docs only", () => {
  assert.equal(docsLink("#docs/ops/postmortem"), "#docs/ops/postmortem");
  for (const bad of ["javascript:alert(1)", "https://example.com", "//x", ""])
    assert.equal(docsLink(bad), undefined);
});
