import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { message, requestIdOf, splitRequestId } from "./api";
import { ErrorBox } from "../components/ui";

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
