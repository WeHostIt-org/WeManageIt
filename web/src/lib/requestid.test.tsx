import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { failure, message, requestIdOf, splitRequestId } from "./api";
import { ErrorBox } from "../components/ui";
import { Failure } from "../files-portal/api";
import { searchGet, SearchError } from "../modules/search/client";

const headers = (h: Record<string, string> = {}) => ({
  get: (name: string) => h[name] ?? null,
});

test("the request ID comes from the error body first", () => {
  assert.equal(
    requestIdOf(
      { error: "x", request_id: "body-1" },
      headers({ "X-Request-ID": "hdr-1" }),
    ),
    "body-1",
  );
});

test("then from the X-Request-ID header", () => {
  assert.equal(
    requestIdOf({ error: "x" }, headers({ "X-Request-ID": "hdr-1" })),
    "hdr-1",
  );
  assert.equal(
    requestIdOf(null, headers({ "X-Request-ID": "hdr-2" })),
    "hdr-2",
  );
});

test("an older Core without either gives none", () => {
  assert.equal(requestIdOf({ error: "x" }, headers()), undefined);
  assert.equal(requestIdOf({ request_id: "" }, headers()), undefined);
  assert.equal(requestIdOf({ request_id: 42 }, headers()), undefined);
});

test("implausible IDs are ignored", () => {
  assert.equal(requestIdOf({ request_id: "<b>x</b>" }, headers()), undefined);
  assert.equal(requestIdOf({ request_id: "a b" }, headers()), undefined);
});

test("message adds the request ID, and splitRequestId takes it off", () => {
  const e = Object.assign(new Error("Not allowed"), { requestId: "abc-123" });
  const text = message(e);
  assert.equal(text, "Not allowed (Request ID: abc-123)");
  assert.deepEqual(splitRequestId(text), {
    text: "Not allowed",
    requestId: "abc-123",
  });
  assert.equal(message(new Error("Plain")), "Plain");
  assert.deepEqual(splitRequestId("Plain"), { text: "Plain" });
});

test("failure carries the request ID of a fetch() refusal", () => {
  const body = { error: "Upload failed", request_id: "req-7" };
  const e = failure(body.error, body, headers());
  assert.equal(message(e), "Upload failed (Request ID: req-7)");
  assert.equal(
    message(failure("Gone", {}, headers({ "X-Request-ID": "hdr-9" }))),
    "Gone (Request ID: hdr-9)",
  );
  assert.equal(message(failure("Old Core", {}, headers())), "Old Core");
});

test("the File Share page's Failure carries the request ID", () => {
  const f = new Failure("Not allowed", 403, { request_id: "fs-1" }, headers());
  assert.equal(message(f), "Not allowed (Request ID: fs-1)");
  assert.equal(message(new Failure("Cancelled", 0, {})), "Cancelled");
});

test("a refused search carries the request ID", async () => {
  const real = globalThis.fetch;
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({ error: "Bad query", at: 3 }), {
      status: 400,
      headers: { "X-Request-ID": "srch-2" },
    })) as typeof fetch;
  try {
    await searchGet("/search/results?q=x");
    assert.ok(false, "searchGet should throw");
  } catch (e) {
    assert.ok(e instanceof SearchError);
    assert.equal((e as SearchError).at, 3);
    assert.equal(message(e), "Bad query (Request ID: srch-2)");
  } finally {
    globalThis.fetch = real;
  }
});

test("ErrorBox shows the request ID apart, with Copy", () => {
  const html = renderToStaticMarkup(
    <ErrorBox error="Not allowed (Request ID: abc-123)" />,
  );
  assert.match(html, /role="alert"/);
  assert.match(
    html,
    /^<div class="error" role="alert">Not allowed<span class="request-id">/,
  );
  assert.match(html, /Request ID: <code class="mono">abc-123<\/code>/);
  assert.match(html, />Copy<\/button>/);
});

test("ErrorBox without a request ID is unchanged", () => {
  assert.equal(
    renderToStaticMarkup(<ErrorBox error="Something failed" />),
    '<div class="error" role="alert">Something failed</div>',
  );
});
