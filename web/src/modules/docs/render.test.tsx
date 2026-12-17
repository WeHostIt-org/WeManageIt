import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { DocsMarkdown, calloutOf } from "./render";
import { parse } from "../wiki/markdown";

const view = { space: "ops", path: "runbooks/backups" };
const html = (md: string, visual = false) =>
  renderToStaticMarkup(<DocsMarkdown source={md} view={{ ...view, visual }} />);

// An XSS corpus: none of these may produce an element or attribute that
// runs script, loads a remote resource or leaves the app by a bad scheme.
const corpus = [
  "<script>alert(1)</script>",
  "<img src=x onerror=alert(1)>",
  '<a href="javascript:alert(1)">x</a>',
  "[x](javascript:alert(1))",
  "[x](JaVaScRiPt:alert(1))",
  "[x]( javascript:alert(1))",
  "[x](java\tscript:alert(1))",
  "[x](&#106;avascript:alert(1))",
  "[x](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)",
  "[x](vbscript:msgbox(1))",
  "[x](file:///etc/passwd)",
  "[x](//evil.example/x)",
  "[x](\\\\evil.example\\x)",
  "![x](javascript:alert(1))",
  "![x](https://tracker.example/pixel.gif)",
  "![x](data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+)",
  '<svg onload="alert(1)"></svg>',
  "<iframe src=https://evil.example></iframe>",
  '<math><mi xlink:href="javascript:alert(1)">x</mi></math>',
  "<style>body{display:none}</style>",
  '<a href="x" style="position:fixed">x</a>',
  "```html\n<script>alert(1)</script>\n```",
  "`<img src=x onerror=alert(1)>`",
  "<details open ontoggle=alert(1)>",
  '[x](https://ok.example "title" onmouseover=alert(1))',
  "<https://ok.example/?a=<script>>",
  "&#60;script&#62;alert(1)&#60;/script&#62;",
  "&#99999999;",
  "> [!NOTE]\n> <img src=x onerror=alert(1)>",
  "| a |\n| --- |\n| <script>x</script> |",
  "- [ ] <b onclick=alert(1)>x</b>",
];

test("untrusted Markdown never yields script, handlers or remote loads", () => {
  for (const md of corpus)
    for (const visual of [false, true]) {
      // Only real tags count: escaped text such as &lt;img onerror&gt; is
      // harmless words on the page.
      const out = (html(md, visual).match(/<[a-z][^>]*>/gi) ?? []).join("\n");
      assert.doesNotMatch(out, /<script/i, md);
      // The app's own icons are the only SVG (lucide, drawn by React).
      assert.doesNotMatch(out, /<(iframe|math|style|object|embed)/i, md);
      assert.doesNotMatch(out, /<svg(?![^>]*class="lucide )/i, md);
      assert.doesNotMatch(out, /\son[a-z]+=/i, md);
      assert.doesNotMatch(
        out,
        /\s(href|src)="\s*(javascript|vbscript|data|file):/i,
        md,
      );
      assert.doesNotMatch(out, /\s(href|src)="\/\//i, md);
      assert.doesNotMatch(out, /<img[^>]+\ssrc="https?:/i, md);
      assert.doesNotMatch(out, /\sstyle="position/i, md);
    }
});

test("safe links keep working", () => {
  const out = html(
    "[docs](https://example.com/a) [mail](mailto:a@example.com)",
  );
  assert.match(out, /href="https:\/\/example.com\/a"/);
  assert.match(out, /rel="noopener noreferrer nofollow"/);
  assert.match(out, /href="mailto:a@example.com"/);
});

test("page links resolve inside the space", () => {
  assert.match(html("[x](restores)"), /href="#docs\/ops\/runbooks\/restores"/);
  assert.match(
    html("[x](./steps)"),
    /href="#docs\/ops\/runbooks\/backups\/steps"/,
  );
  assert.match(
    html("[x](../setup#ports)"),
    /href="#docs\/ops\/setup\?h=ports"/,
  );
  assert.match(html("[x](/top)"), /href="#docs\/ops\/top"/);
  // Above the space: shown as text, not a link.
  assert.doesNotMatch(html("[x](../../../out)"), /<a /);
});

test("only stored images load; others are links", () => {
  const id = "0b9f2a64-8b0e-4a39-9d55-2f9a3c6b1e01";
  assert.match(
    html(`![chart](/api/docs/attachments/${id})`),
    /<img[^>]+src="\/api\/docs\/attachments\//,
  );
  const other = html("![chart](https://cdn.example/x.png)");
  assert.doesNotMatch(other, /<img/);
  assert.match(other, /<a href="https:\/\/cdn.example\/x.png"/);
  assert.doesNotMatch(
    html(`![x](/api/docs/attachments/${id}/../../me)`),
    /<img/,
  );
});

test("callouts, tasks and diagrams render", () => {
  const out = html("> [!WARNING]\n> Check the disk first.");
  assert.match(out, /class="docs-callout warning"/);
  assert.match(out, /Warning/);
  assert.match(out, /Check the disk first/);
  assert.match(html("- [x] done\n- [ ] todo"), /type="checkbox"/);
  // A diagram waits for its picture; its source shows meanwhile, as text.
  const d = html("```mermaid\nflowchart LR\n  A-->B\n```");
  assert.match(d, /docs-diagram/);
  assert.match(d, /A--&gt;B/);
  const blocks = parse("> [!TIP] Inline tip");
  const c = calloutOf(blocks[0]);
  assert.equal(c?.kind, "TIP");
});

test("visual copy keeps Markdown addresses without following them", () => {
  const out = html("[x](../setup) ![y](https://cdn.example/y.png)", true);
  assert.match(out, /data-href="..\/setup"/);
  assert.doesNotMatch(out, /<a [^>]*\shref=/);
  assert.match(out, /data-src="https:\/\/cdn.example\/y.png"/);
  assert.doesNotMatch(out, /<img[^>]+ src=/);
});
