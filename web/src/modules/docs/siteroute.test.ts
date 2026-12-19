import { assert, test } from "../observe/lib/testing";
import { routeStatus, routeTargetProblem, type SiteRouting } from "./SiteRoute";

// WMI-2308: Route Through takes only an http or https address without a
// path, and says what happens next.
const base: SiteRouting = {
  via: "dev.example.router|a",
  target: "https://wmi.example.com",
  defaultTarget: "",
  state: "none",
  host: "",
  note: "",
  error: "",
  at: null,
  routers: [],
  version: 1,
};

test("a route target is an http or https address without a path", () => {
  assert.equal(routeTargetProblem("https://wmi.example.com/"), "");
  assert.equal(routeTargetProblem("http://10.0.0.5:8080"), "");
  for (const bad of [
    "",
    "wmi.example.com",
    "ftp://wmi.example.com",
    "https://wmi.example.com/docs",
    "https://user@wmi.example.com",
    "https://wmi.example.com?x=1",
  ])
    assert.ok(routeTargetProblem(bad) !== "", bad);
});

test("the route panel says what happens next", () => {
  assert.equal(routeStatus({ ...base, via: "" }, true), "");
  assert.ok(
    routeStatus(base, false).includes("once the host name is verified"),
  );
  assert.ok(routeStatus(base, true).includes("within a minute"));
  assert.equal(
    routeStatus({ ...base, state: "made", host: "docs.example.com" }, true),
    "Route made for docs.example.com.",
  );
  assert.equal(
    routeStatus(
      { ...base, state: "failed", error: "Making the route failed" },
      true,
    ),
    "Making the route failed",
  );
});
