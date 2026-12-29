import { assert, test } from "../observe/lib/testing";
import {
  choiceQuery,
  duration,
  items,
  listOf,
  matchingSite,
  routeFrom,
  routeHash,
  snippet,
  valueLabel,
  type Site,
} from "./model";

const totals = {
  visitors: 1200,
  visits: 1500,
  views: 4200,
  events: 30,
  bounce: 0.421,
  seconds: 95,
};
const nothing = {
  visitors: 0,
  visits: 0,
  views: 0,
  events: 0,
  bounce: null,
  seconds: null,
};

test("the report's numbers, with the period before only when there was one", () => {
  const now = items({ totals, previous: { ...totals, visitors: 900 } });
  assert.deepEqual(
    now.map((i) => i.value),
    [
      (1200).toLocaleString(),
      (1500).toLocaleString(),
      (4200).toLocaleString(),
      "42%",
      "1 min 35 s",
    ],
  );
  assert.equal(now[0].detail, "Was 900");
  assert.ok(
    items({ totals, previous: nothing }).every((i) => i.detail === undefined),
  );
  assert.equal(
    items({ totals: nothing, previous: nothing })[3].value,
    "No data",
  );
  assert.equal(duration(8.4), "8 s");
});

test("the address keeps the site, tab, period and filters", () => {
  const r = {
    site: "s1",
    tab: "live",
    days: "7",
    from: "",
    to: "",
    filters: { page: "/a b?x=1", source: "" },
  };
  assert.deepEqual(routeFrom(routeHash(r)), r);
  assert.equal(
    routeHash({ ...r, site: "", tab: "overview", days: "30", filters: {} }),
    "#Web%20analytics",
  );
  // Chosen dates replace the period.
  assert.equal(
    choiceQuery({ ...r, from: "2026-01-01", to: "2026-01-31", filters: {} }),
    "from=2026-01-01&to=2026-01-31",
  );
  // Only known filters are taken from an address.
  assert.deepEqual(routeFrom("#Web%20analytics?evil=1&os=Linux").filters, {
    os: "Linux",
  });
});

test("empty values are named, and unknown countries stay as they are", () => {
  assert.equal(valueLabel("source", ""), "Direct");
  assert.equal(valueLabel("country", ""), "Unknown");
  assert.equal(valueLabel("country", "<b>"), "<b>");
  assert.equal(valueLabel("campaign", ""), "Not set");
});

test("the snippet says when signals are not respected", () => {
  const line = snippet("https://wemanageit.example.com", {
    key: "abc",
    respectSignals: true,
  });
  assert.equal(
    line,
    '<script defer src="https://wemanageit.example.com/hooks/web-analytics/script.js" data-site="abc"></script>',
  );
  assert.ok(
    snippet("", { key: "abc", respectSignals: false }).includes(
      ' data-signals="off"',
    ),
  );
  assert.deepEqual(listOf("example.com, example.org\nexample.com"), [
    "example.com",
    "example.org",
  ]);
});

test("a website is matched to the site that counts its domain", () => {
  const site = (id: string, ...domains: string[]) =>
    ({ id, domains }) as unknown as Site;
  const sites = [
    site("above", "example.com"),
    site("shop", "shop.example.com"),
  ];
  assert.equal(matchingSite(sites, ["Shop.example.com"])?.id, "shop");
  assert.equal(matchingSite(sites, ["www.example.com"])?.id, "above");
  assert.equal(matchingSite(sites, ["notexample.com"]), undefined);
  assert.equal(matchingSite([], ["example.com"]), undefined);
});
