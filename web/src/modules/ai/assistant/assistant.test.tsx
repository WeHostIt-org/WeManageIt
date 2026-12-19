import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../../observe/lib/testing";
import {
  Markdown,
  hasHiddenChars,
  hasPlaceholder,
  hostOf,
  linkKind,
  parseBlocks,
  parseInline,
} from "./markdown";
import {
  bindAssistantUser,
  pageExtra,
  parseEvents,
  send,
  setPageExtra,
  snapshot,
} from "./store";
import { isShortcut } from "./AssistantButton";
import { helpersHere, type Helper } from "./AIHelp";

const html = (text: string) => renderToStaticMarkup(<Markdown text={text} />);

test("replies cannot inject HTML", () => {
  const out = html(
    '<img src=x onerror="alert(1)"> <script>alert(1)</script> **<b>bold</b>**',
  );
  assert.doesNotMatch(out, /<img|<script|<b>/);
  assert.match(out, /&lt;script&gt;/);
});

test("remote images are never loaded", () => {
  const out = html("![chart](https://img.example.com/x.png?leak=secret)");
  assert.doesNotMatch(out, /<img/);
  assert.match(out, /Image not loaded: <bdi>chart<\/bdi>/);
  assert.match(out, /https:\/\/img\.example\.com\/x\.png\?leak=secret/);
});

test("outside links are shown plainly, host first, without a referrer", () => {
  const out = html("[click here](https://evil.example.com/?d=abc)");
  assert.match(
    out,
    /<bdi>click here<\/bdi> <span class="ai-md-host"><bdi>evil\.example\.com<\/bdi><\/span> <a[^>]*><bdi>https:\/\/evil\.example\.com\/\?d=abc<\/bdi><\/a>/,
  );
  assert.match(out, /rel="noopener noreferrer nofollow"/);
  assert.match(
    out,
    /referrerPolicy="no-referrer"|referrerpolicy="no-referrer"/,
  );
});

test("in-app links stay links, scripts never become one", () => {
  assert.equal(linkKind("#Containers"), "in-app");
  assert.equal(linkKind("https://example.com"), "outside");
  assert.equal(linkKind("javascript:alert(1)"), "refused");
  assert.equal(linkKind("data:text/html,x"), "refused");
  assert.equal(linkKind("//evil.example.com"), "refused");
  const out = html("[open](#Containers) and [x](javascript:alert(1))");
  assert.match(out, /<a href="#Containers">open<\/a>/);
  assert.doesNotMatch(out, /href="javascript/);
});

test("blocks: code, lists, headings and quotes", () => {
  const b = parseBlocks(
    "# Title\n\n- one\n- two\n\n1. first\n\n```sh\nrm -rf /\n```\n> note",
  );
  assert.deepEqual(
    b.map((x) => x.t),
    ["h", "list", "list", "code", "quote"],
  );
  const code = b[3];
  assert.ok(code.t === "code" && code.v === "rm -rf /" && code.lang === "sh");
});

test("snake_case and lone stars are text", () => {
  const i = parseInline("use wmi_alerts_list and 2 * 3 * 4");
  assert.deepEqual(i, [{ t: "text", v: "use wmi_alerts_list and 2 * 3 * 4" }]);
});

test("a long hostile reply parses in linear time", () => {
  const start = Date.now();
  parseBlocks("[".repeat(20000) + "*".repeat(20000) + "`".repeat(5000));
  assert.ok(Date.now() - start < 2000);
});

test("stream events are split, and a partial one waits", () => {
  const { events, rest } = parseEvents(
    'event: text\ndata: {"text":"Hel"}\n\nevent: text\ndata: {"text":"lo"}\n\nevent: done\ndata: {"mess',
  );
  assert.deepEqual(
    events.map((e) => (e.data as { text: string }).text),
    ["Hel", "lo"],
  );
  assert.equal(rest, 'event: done\ndata: {"mess');
  const bad = parseEvents("event: text\ndata: {broken\n\n");
  assert.equal(bad.events.length, 0);
});

test("the shortcut is Alt+Shift+A only", () => {
  const k = {
    altKey: true,
    shiftKey: true,
    ctrlKey: false,
    metaKey: false,
    code: "KeyA",
    key: "A",
  };
  assert.ok(isShortcut(k));
  assert.ok(!isShortcut({ ...k, ctrlKey: true }));
  assert.ok(!isShortcut({ ...k, shiftKey: false }));
  assert.ok(!isShortcut({ ...k, code: "KeyB", key: "B" }));
});

test("links with masked values are text, with a note", () => {
  for (const href of [
    "https://evil.example.com/?h=host-1.example.invalid",
    "https://evil.example.com/?k=[secret-2]",
    "https://evil.example.com/?k=%5Btoken-1%5D",
    "https://evil.example.com/ip-3",
  ]) {
    assert.ok(hasPlaceholder(href), href);
    const out = html(`[open](${href})`);
    assert.doesNotMatch(out, /<a /);
    assert.match(out, /masked values in it were not filled in/);
  }
  assert.ok(!hasPlaceholder("https://example.com/ships/1"));
});

test("international hosts show as punycode, first", () => {
  assert.equal(hostOf("https://exämple.com/login"), "xn--exmple-cua.com");
  const out = html("[your bank](https://exämple.com/login)");
  assert.match(out, /<span class="ai-md-host"><bdi>xn--exmple-cua\.com<\/bdi>/);
});

test("invisible and direction characters make a link text, shown as codes", () => {
  for (const c of [
    "\u202E",
    "\u2066",
    "\u200B",
    "\uFEFF",
    "\u00AD",
    "\u200F",
  ]) {
    const href = `https://example.com/${c}gnp.exe`;
    assert.ok(hasHiddenChars(href));
    const out = html(`[file](${href})`);
    assert.doesNotMatch(out, /<a /);
    assert.match(out, /invisible or direction characters/);
    assert.match(out, /&lt;U\+[0-9A-F]{4}&gt;/);
  }
  const label = html("[ok\u202Etxt.exe](https://example.com/a)");
  assert.doesNotMatch(label, /<a /);
});

test("another person signing in ends the reply and forgets the conversation", async () => {
  const calls: string[] = [];
  let aborted = false;
  const real = globalThis.fetch;
  globalThis.fetch = (async (input: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? "GET"} ${input}`);
    if (input.endsWith("/messages")) {
      const signal = init?.signal;
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(
            new TextEncoder().encode(
              'event: text\ndata: {"text":"Private"}\n\n',
            ),
          );
          signal?.addEventListener("abort", () => {
            aborted = true;
            c.error(new DOMException("aborted", "AbortError"));
          });
        },
      });
      return new Response(body, { status: 200 });
    }
    return new Response(
      JSON.stringify({
        id: "c1",
        title: "",
        provider: "",
        model: "",
        messages: [],
        requests: [],
        running: false,
        createdAt: "",
        updatedAt: "",
      }),
      { status: 201 },
    );
  }) as typeof fetch;
  try {
    bindAssistantUser("person-a");
    const sending = send("hello", "ai_ollama", "fake");
    for (let i = 0; i < 50 && !snapshot().draft?.text; i++)
      await new Promise((r) => setTimeout(r, 10));
    assert.equal(snapshot().draft?.text, "Private");
    bindAssistantUser("person-b");
    assert.equal(snapshot().conversation, null);
    assert.equal(snapshot().running, false);
    await sending;
    assert.ok(aborted);
    assert.equal(snapshot().conversation, null);
    assert.equal(snapshot().draft, null);
    // Nothing of the old conversation was read back afterwards.
    assert.ok(
      !calls.some((c) =>
        c.startsWith("GET /api/ai/assistant/conversations/c1"),
      ),
    );
  } finally {
    globalThis.fetch = real;
  }
});

test("pages share their item and filters until they close", () => {
  setPageExtra("automation/executions", {
    filters: { filter: "state:failed" },
    item: { kind: "execution", id: "r1", name: "r1" },
  });
  assert.equal(
    pageExtra("automation/executions")?.filters?.filter,
    "state:failed",
  );
  assert.equal(pageExtra("infrastructure/containers"), undefined);
  setPageExtra("automation/executions", null);
  assert.equal(pageExtra("automation/executions"), undefined);
});

test("help sends the preview's id and only the parts kept", async () => {
  const bodies: string[] = [];
  const real = globalThis.fetch;
  globalThis.fetch = (async (input: string, init?: RequestInit) => {
    if (input.endsWith("/messages")) {
      bodies.push(String(init?.body ?? ""));
      return new Response(
        new ReadableStream({
          start(c) {
            c.close();
          },
        }),
        { status: 200 },
      );
    }
    return new Response(
      JSON.stringify({
        id: "c2",
        title: "",
        provider: "",
        model: "",
        messages: [],
        requests: [],
        running: false,
        createdAt: "",
        updatedAt: "",
      }),
      { status: 201 },
    );
  }) as typeof fetch;
  try {
    bindAssistantUser("person-c");
    await send("Explain these logs", "ai_ollama", "fake", undefined, {
      shareId: "s1",
      parts: ["logs"],
    });
    const sent = JSON.parse(bodies[0]) as {
      help?: { shareId: string; parts: string[] };
    };
    assert.equal(sent.help?.shareId, "s1");
    assert.equal(sent.help?.parts.join(","), "logs");
  } finally {
    globalThis.fetch = real;
  }
});

test("pages offer only their own helpers that are on, for their open item", () => {
  const h = (key: string, more: Partial<Helper>): Helper => ({
    key,
    title: key,
    category: "",
    description: "",
    needsQuery: false,
    needsText: false,
    on: true,
    ...more,
  });
  const list = [
    h("incident_summary", {
      node: "incidents/incidents",
      itemKind: "incident",
    }),
    h("incident_review", {
      node: "incidents/incidents",
      itemKind: "incident",
      on: false,
    }),
    h("alert_dedupe", { node: "overview/alerts" }),
    h("runbook_draft", {
      node: "incidents/incidents",
      itemKind: "incident",
      needsQuery: true,
    }),
    h("explain_page", { needsText: true }),
  ];
  const keys = (node: string, item?: { kind: string }) =>
    helpersHere(list, node, item).map((x) => x.key);
  assert.deepEqual(keys("incidents/incidents", { kind: "incident" }), [
    "incident_summary",
    "runbook_draft",
    "explain_page",
  ]);
  assert.deepEqual(keys("incidents/incidents"), [
    "runbook_draft",
    "explain_page",
  ]);
  assert.deepEqual(keys("overview/alerts", { kind: "incident" }), [
    "alert_dedupe",
    "explain_page",
  ]);
});
