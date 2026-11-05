import { assert, test } from "./testing";
import {
  markdownToHtml,
  renderMarkdown,
  safeImageUrl,
  sanitizeHtml,
} from "./sanitize";

// An XSS corpus (OWASP filter evasion cheat sheet and friends). After
// sanitizing, no output may hold a script element, an event handler, a
// javascript:/vbscript:/data: link or a style/iframe/object element.
const corpus = [
  "<script>alert(1)</script>",
  "<SCRIPT SRC=//x.test/x.js></SCRIPT>",
  "<img src=x onerror=alert(1)>",
  '<img src="javascript:alert(1)">',
  "<IMG SRC=JaVaScRiPt:alert('XSS')>",
  '<img src="jav&#x09;ascript:alert(1)">',
  '<a href="javascript:alert(1)">x</a>',
  '<a href="  javascript:alert(1)">x</a>',
  '<a href="jav&#x61;script:alert(1)">x</a>',
  '<a href="java\tscript:alert(1)">x</a>',
  '<a href="&#106;&#97;&#118;&#97;&#115;&#99;&#114;&#105;&#112;&#116;&#58;alert(1)">x</a>',
  '<a href="vbscript:msgbox(1)">x</a>',
  '<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>',
  "<svg onload=alert(1)>",
  "<svg><script>alert(1)</script></svg>",
  "<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>",
  "<iframe src=javascript:alert(1)></iframe>",
  "<object data=javascript:alert(1)></object>",
  "<embed src=javascript:alert(1)>",
  "<body onload=alert(1)>",
  '<div style="background:url(javascript:alert(1))">x</div>',
  "<style>@import 'javascript:alert(1)';</style>",
  "<link rel=stylesheet href=javascript:alert(1)>",
  "<meta http-equiv=refresh content='0;url=javascript:alert(1)'>",
  "<form action=javascript:alert(1)><button>x</button></form>",
  "<input onfocus=alert(1) autofocus>",
  "<details open ontoggle=alert(1)>",
  "<p onclick='alert(1)' title=ok>x</p>",
  "<<script>script>alert(1)<</script>/script>",
  "<scr<script>ipt>alert(1)</script>",
  "<img/src=x/onerror=alert(1)>",
  '<img src=x onerror="alert(1)"//',
  '<a href="#" onmouseover=alert(1)>x</a>',
  "<!--<img src=x onerror=alert(1)>-->",
  '<noscript><p title="</noscript><img src=x onerror=alert(1)>">',
  "<template><img src=x onerror=alert(1)></template>",
  "<textarea><img src=x onerror=alert(1)></textarea>",
  "<a href='//evil.test' target=_self>x</a>",
  "<img src='//evil.test/x.png'>",
  "<img src='https://evil.test/x.png'>",
  "<img src='data:image/svg+xml;base64,PHN2Zz48L3N2Zz4='>",
  "<base href=javascript:alert(1)//>",
  '<a href="javascript&colon;alert(1)">x</a>',
  "<video><source onerror=alert(1)></video>",
  "<isindex type=image src=1 onerror=alert(1)>",
  "<xmp><img src=x onerror=alert(1)></xmp>",
];

function unsafe(html: string): string | null {
  const lower = html.toLowerCase();
  if (
    /<\s*(script|style|iframe|object|embed|svg|math|link|meta|base|form|input|textarea|template|video|noscript|body)/.test(
      lower,
    )
  )
    return "dangerous element";
  if (/<[^>]*\son[a-z]+\s*=/.test(lower)) return "event handler";
  if (/(href|src)\s*=\s*"\s*(javascript|vbscript|data:text)/.test(lower))
    return "dangerous url";
  if (
    /javascript:/.test(lower) &&
    /<a |<img /.test(lower) &&
    /(href|src)="[^"]*javascript:/.test(lower)
  )
    return "javascript url";
  if (/\sstyle\s*=/.test(lower)) return "style attribute";
  return null;
}

test("XSS corpus is neutralized", () => {
  for (const input of corpus) {
    const out = sanitizeHtml(input);
    const why = unsafe(out);
    assert.equal(why, null, `${input}\n  -> ${out} (${why})`);
  }
});

test("markdown with embedded attacks is neutralized", () => {
  for (const input of corpus) {
    const out = renderMarkdown(
      `Text ${input} and [link](javascript:alert(1)) ![i](javascript:alert(1))`,
    );
    assert.equal(unsafe(out), null, `${input}\n  -> ${out}`);
  }
});

test("allowed markup survives", () => {
  assert.equal(
    sanitizeHtml('<p title="t">Hi <b>there</b></p>'),
    '<p title="t">Hi <b>there</b></p>',
  );
  assert.equal(
    sanitizeHtml(
      '<a href="https://x.test/a?b=1&amp;c=2" target="_blank">x</a>',
    ),
    '<a href="https://x.test/a?b=1&amp;c=2" target="_blank" rel="noopener noreferrer">x</a>',
  );
  assert.equal(
    sanitizeHtml("<ul><li>a<li>b</ul>"),
    "<ul><li>a<li>b</li></li></ul>",
  );
  assert.equal(
    sanitizeHtml("<table><tr><td colspan=2>x</td></tr></table>"),
    '<table><tr><td colspan="2">x</td></tr></table>',
  );
  assert.equal(sanitizeHtml("<p>unclosed"), "<p>unclosed</p>");
  assert.equal(sanitizeHtml("a < b > c"), "a &lt; b &gt; c");
  assert.equal(sanitizeHtml("<custom>text</custom>"), "text");
  assert.equal(sanitizeHtml("<script>bad()</script>after"), "after");
});

test("images: only embedded or same-origin", () => {
  assert.ok(safeImageUrl("/img/logo.png"));
  assert.ok(safeImageUrl("logo.png"));
  assert.ok(safeImageUrl("data:image/png;base64,iVBORw0KGgo="));
  assert.ok(!safeImageUrl("https://evil.test/x.png"));
  assert.ok(!safeImageUrl("//evil.test/x.png"));
  assert.ok(!safeImageUrl("\\\\evil.test\\x.png"));
  assert.ok(!safeImageUrl("data:image/svg+xml;base64,AAAA"));
  assert.ok(!safeImageUrl("javascript:alert(1)"));
});

test("markdown renders the common blocks", () => {
  const html = markdownToHtml(
    "# Title\n\nSome **bold** and *em* and `code` [link](https://x.test).\n\n- one\n- two\n\n1. first\n2. second\n\n> quote\n\n```\na < b\n```\n\n| a | b |\n|---|--:|\n| 1 | 2 |\n\n---",
  );
  assert.match(html, /<h1>Title<\/h1>/);
  assert.match(html, /<strong>bold<\/strong>/);
  assert.match(html, /<em>em<\/em>/);
  assert.match(html, /<code>code<\/code>/);
  assert.match(html, /<a href="https:\/\/x.test">link<\/a>/);
  assert.match(html, /<ul><li>one<\/li><li>two<\/li><\/ul>/);
  assert.match(html, /<ol><li>first<\/li><li>second<\/li><\/ol>/);
  assert.match(html, /<blockquote><p>quote<\/p><\/blockquote>/);
  assert.match(html, /<pre><code>a &lt; b<\/code><\/pre>/);
  assert.match(html, /<td align="right">2<\/td>/);
  assert.match(html, /<hr>/);
});
