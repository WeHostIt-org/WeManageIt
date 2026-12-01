import { assert, test } from "../modules/observe/lib/testing";
import {
  CLIENT_ERRORS_PATH,
  MAX_REPORTS,
  createReporter,
  pageOf,
  type ClientError,
} from "./report";

function setup({
  signedIn = true,
  status = 204,
  hash = "#Containers?q=secret",
}: { signedIn?: boolean; status?: number; hash?: string } = {}) {
  const sent: ClientError[] = [];
  const state = { signedIn, status, fail: false };
  const report = createReporter({
    send: (body) => {
      sent.push(JSON.parse(body));
      if (state.fail) return Promise.reject(new TypeError("offline"));
      return Promise.resolve({ status: state.status });
    },
    signedIn: () => state.signedIn,
    location: () => ({ pathname: "/", hash }),
    userAgent: () => "TestBrowser/1.0",
    version: "main-abc123",
  });
  return { report, sent, state };
}
const tick = () => new Promise((r) => setTimeout(r, 0));

test("the endpoint path is one constant", () => {
  assert.equal(CLIENT_ERRORS_PATH, "/api/client-errors");
});

test("a report carries the error, the page and the build", () => {
  const { report, sent } = setup();
  const e = new TypeError("x is undefined");
  e.stack = "TypeError: x is undefined\n    at Page (Page.tsx:3)";
  report(e, "\n    at Page\n    at App");
  assert.equal(sent.length, 1);
  assert.deepEqual(sent[0], {
    message: "TypeError: x is undefined",
    stack: "TypeError: x is undefined\n    at Page (Page.tsx:3)",
    component_stack: "\n    at Page\n    at App",
    url: "/#Containers",
    user_agent: "TestBrowser/1.0",
    app_version: "main-abc123",
  });
});

test("the page leaves out queries, IDs and tokens", () => {
  assert.equal(pageOf({ pathname: "/", hash: "" }), "/");
  assert.equal(
    pageOf({ pathname: "/", hash: "#Executions?state=failed" }),
    "/#Executions",
  );
  assert.equal(
    pageOf({ pathname: "/", hash: "#/shared/run/s3cr3t-token" }),
    "/#shared",
  );
  assert.equal(
    pageOf({ pathname: "/", hash: "#dashboard/team-a" }),
    "/#dashboard",
  );
  assert.equal(pageOf({ pathname: "/apps/x", hash: "" }), "/apps/x");
});

test("nothing is sent while nobody is signed in", () => {
  const { report, sent } = setup({ signedIn: false });
  report(new Error("boom"));
  assert.equal(sent.length, 0);
});

test("the same error is sent once", () => {
  const { report, sent } = setup();
  // The same throw site, three times.
  const boom = () => new Error("boom");
  const e = boom();
  report(e);
  report(e);
  report(boom());
  assert.equal(sent.length, 1);
});

test("at most MAX_REPORTS per page load", () => {
  const { report, sent } = setup();
  for (let i = 0; i < MAX_REPORTS + 5; i++) report(new Error("boom " + i));
  assert.equal(sent.length, MAX_REPORTS);
});

test("a Core without the endpoint (404) turns reporting off", async () => {
  const { report, sent } = setup({ status: 404 });
  report(new Error("first"));
  await tick();
  report(new Error("second"));
  assert.equal(sent.length, 1);
});

test("a failed send never throws", async () => {
  const { report, sent, state } = setup();
  state.fail = true;
  report(new Error("offline"));
  await tick();
  assert.equal(sent.length, 1);
});

test("API refusals and browser noise are not reported", () => {
  const { report, sent } = setup();
  report(Object.assign(new Error("Forbidden"), { status: 403 }));
  report(
    new Error("ResizeObserver loop completed with undelivered notifications"),
  );
  report("Script error.");
  report(undefined);
  assert.equal(sent.length, 0);
});

test("non-Error rejections are described", () => {
  const { report, sent } = setup();
  report("plain text");
  report({ code: 7 });
  assert.equal(sent[0].message, "plain text");
  assert.equal(sent[1].message, '{"code":7}');
});
