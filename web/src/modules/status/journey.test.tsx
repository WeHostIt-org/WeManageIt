import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { Compared, RunDetail } from "./JourneyRuns";
import {
  bars,
  expectSources,
  failedAt,
  firstHost,
  forType,
  headersFrom,
  headerText,
  isJourney,
  journeyOf,
  leastInterval,
  move,
  saveSources,
  secretRows,
  storedSecrets,
  timing,
  type JourneyRun,
} from "./journey";

const html = renderToStaticMarkup;
const run = (patch: Partial<JourneyRun> = {}): JourneyRun => ({
  id: "r1",
  at: "2026-12-20T10:00:00Z",
  vantage: "core",
  vantageName: "WeManageIt",
  up: false,
  latencyMs: 400,
  message: "Pay: answered 500",
  late: false,
  screenshot: false,
  steps: [
    { name: "Sign in", state: "passed", startMs: 0, durationMs: 100 },
    {
      name: "Pay",
      state: "failed",
      startMs: 100,
      durationMs: 300,
      status: 500,
      tries: 2,
      message: "answered 500",
      dnsMs: 5,
      waitMs: 290,
    },
    { name: "Sign out", state: "skipped", startMs: 0, durationMs: 0 },
  ],
  ...patch,
});

test("journeys have their own shortest intervals", () => {
  assert(isJourney("journey") && isJourney("browser-journey"));
  assert(!isJourney("http"));
  assert(leastInterval("journey") === 60);
  assert(leastInterval("browser-journey") === 300);
  assert(leastInterval("http") === 20);
});

test("a new journey starts with one step of its type", () => {
  assert(journeyOf({}, false).steps[0].method === "GET");
  assert(journeyOf({}, true).steps[0].action === "open");
  const kept = journeyOf({ journey: { steps: [{ name: "A" }] } }, false);
  assert(kept.steps[0].name === "A");
});

test("changing the type keeps what fits and drops the rest", () => {
  const j = {
    steps: [
      {
        name: "Sign in",
        url: "https://shop.example.com",
        method: "POST",
        body: "x",
      },
    ],
    screenshot: true,
  };
  const browser = forType(j, true);
  assert(browser.steps[0].action === "open" && !browser.steps[0].body);
  assert(browser.steps[0].url === "https://shop.example.com");
  const back = forType(browser, false);
  assert(!back.steps[0].action && back.screenshot === undefined);
  assert(forType(j, false).steps[0].body === "x");
});

test("stored secrets show by name with nothing in them", () => {
  const names = storedSecrets(["journey.secrets.PASSWORD", "remoteBrowser"]);
  assert(names.join() === "PASSWORD");
  assert(secretRows({ steps: [] }, names).PASSWORD === "");
  // Once edited, only what the editor holds counts.
  assert(
    Object.keys(secretRows({ steps: [], secrets: {} }, names)).length === 0,
  );
});

test("steps move within the list only", () => {
  assert(move([1, 2, 3], 0, 1).join() === "2,1,3");
  assert(move([1, 2, 3], 0, -1).join() === "1,2,3");
  assert(move([1, 2, 3], 2, 3).join() === "1,2,3");
});

test("headers are read one per line, with colons in their value", () => {
  const h = headersFrom("Accept: text/html\nReferer: https://a.example.com\nx");
  assert(h?.Referer === "https://a.example.com" && Object.keys(h).length === 2);
  assert(headerText(h).startsWith("Accept: text/html"));
  assert(headersFrom("  ") === undefined);
});

test("a journey's address is its first step's host", () => {
  assert(
    firstHost({
      steps: [
        { name: "a", url: "{{base}}/x" },
        { name: "b", url: "https://shop.example.com:8443/login?x=1" },
      ],
    }) === "shop.example.com:8443",
  );
  assert(firstHost(undefined) === "");
});

test("the time line stays within its track", () => {
  const list = bars([
    { startMs: 0, durationMs: 100 },
    { startMs: 100, durationMs: 300 },
    { startMs: 400, durationMs: 0 },
  ]);
  assert(list[1].left === 25 && list[1].width === 75);
  assert(list.every((b) => b.left + b.width <= 100 && b.width >= 1));
  assert(bars([]).length === 0);
});

test("sources differ between requests and pages", () => {
  const ids = (l: [string, string][]) => l.map(([id]) => id);
  assert(ids(saveSources(false)).includes("json"));
  assert(!ids(saveSources(true)).includes("json"));
  assert(ids(expectSources(true)).includes("title"));
  assert(!ids(expectSources(false)).includes("title"));
});

test("a run says in words which step failed and why", () => {
  const r = run();
  assert(failedAt(r) === "Pay");
  assert(timing(r.steps[1]) === "DNS 5 ms, wait 290 ms");
  const page = html(<RunDetail run={r} />);
  for (const want of ["Failed", "Not Run", "HTTP 500", "2 tries", "Time Line"])
    assert(page.includes(want), want);
  assert(!page.includes("<img"), "a picture nobody asked for");
});

test("a page's requests, errors and refused hosts are listed as text", () => {
  const page = html(
    <RunDetail
      run={run({
        requests: [
          {
            method: "GET",
            url: "https://shop.example.com/a.js",
            type: "Script",
            startMs: 0,
            durationMs: 9,
            error: "blocked",
          },
        ],
        console: ["<script>alert(1)</script>"],
        blocked: ["ads.example.net"],
      })}
      picture="/api/x/screenshot"
    />,
  );
  assert(page.includes("Page Requests (1)") && page.includes("blocked"));
  assert(page.includes("ads.example.net") && !page.includes("<script>"));
  assert(page.includes('alt="The page when Pay failed"'));
});

test("vantage points are compared step by step", () => {
  const page = html(
    <Compared
      latest={[
        run(),
        run({
          id: "r2",
          vantage: "e1",
          vantageName: "web-01",
          up: true,
          steps: [
            { name: "Sign in", state: "passed", startMs: 0, durationMs: 50 },
          ],
        }),
      ]}
    />,
  );
  assert(page.includes("web-01") && page.includes("WeManageIt"));
  assert(page.includes("Whole Journey") && page.includes("Not Run"));
});
