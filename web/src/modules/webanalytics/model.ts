// Web Analytics' shapes (internal/modules/webanalytics) and wording.

export type Goal = { name: string; kind: "page" | "event"; match: string };
export type Funnel = { name: string; steps: Goal[] };
export type SiteSettings = {
  name: string;
  domains: string[];
  enabled: boolean;
  timezone: string;
  keepMonths: number;
  respectSignals: boolean;
  adClicks: boolean;
  keepQuery: string[];
  goals: Goal[];
  funnels: Funnel[];
  report: "off" | "weekly" | "monthly";
  logServer: string;
  logPath: string;
};
export type Site = SiteSettings & {
  id: string;
  key: string;
  revision: number;
  lastAt: string | null;
  events: number;
  refused: number;
  logState: string;
  logMessage: string;
  createdAt: string;
};
export type SiteSecret = Site & { secret: string };
export type SiteList = {
  sites: Site[];
  manage: boolean;
  tenant: boolean;
  /** Imported rows the tenant may keep, and how many it does. */
  importRows: number;
  imported: number;
};
export type Totals = {
  visitors: number;
  visits: number;
  views: number;
  events: number;
  bounce: number | null;
  seconds: number | null;
};
export type Row = {
  value: string;
  visitors: number;
  visits: number;
  count: number;
};
export type Report = {
  site: string;
  timezone: string;
  from: string;
  to: string;
  totals: Totals;
  previous: Totals;
  unit: "hour" | "day" | "week" | "month";
  series: { at: string; visitors: number; visits: number; views: number }[];
  breakdowns: Record<string, Row[]>;
  goals: (Goal & { visits: number; rate: number | null })[];
  funnels: {
    name: string;
    steps: (Goal & {
      visits: number;
      rate: number | null;
      kept: number | null;
    })[];
  }[];
  imported: boolean;
};
export type Live = { visitors: number; minutes: number[]; pages: Row[] };
export type Share = {
  id: string;
  name: string;
  expiresAt: string;
  createdBy: string;
  createdAt: string;
};
export type View = { id: string; name: string; query: string };

export const newSite: SiteSettings = {
  name: "",
  domains: [],
  enabled: true,
  timezone: "UTC",
  keepMonths: 24,
  respectSignals: true,
  adClicks: false,
  keepQuery: [],
  goals: [],
  funnels: [],
  report: "off",
  logServer: "",
  logPath: "",
};

export const settingsOf = (s: Site): SiteSettings => ({
  name: s.name,
  domains: s.domains,
  enabled: s.enabled,
  timezone: s.timezone,
  keepMonths: s.keepMonths,
  respectSignals: s.respectSignals,
  adClicks: s.adClicks,
  keepQuery: s.keepQuery,
  goals: s.goals,
  funnels: s.funnels,
  report: s.report,
  logServer: s.logServer,
  logPath: s.logPath,
});

export const periods: [string, string][] = [
  ["1", "Today"],
  ["7", "Last 7 Days"],
  ["30", "Last 30 Days"],
  ["90", "Last 90 Days"],
  ["365", "Last 12 Months"],
];

/** panels group the breakdowns as the report shows them. */
export const panels: {
  title: string;
  count: string;
  dimensions: [string, string][];
}[] = [
  {
    title: "Pages",
    count: "Views",
    dimensions: [
      ["page", "Pages"],
      ["entry", "Entry Pages"],
      ["exit", "Exit Pages"],
    ],
  },
  {
    title: "Sources",
    count: "Views",
    dimensions: [
      ["source", "Sources"],
      ["referrer", "Referrers"],
      ["medium", "Campaign Mediums"],
      ["campaign", "Campaigns"],
    ],
  },
  {
    title: "Countries",
    count: "Views",
    dimensions: [["country", "Countries"]],
  },
  {
    title: "Devices",
    count: "Views",
    dimensions: [
      ["device", "Devices"],
      ["browser", "Browsers"],
      ["os", "Operating Systems"],
    ],
  },
  {
    title: "Events",
    count: "Times",
    dimensions: [
      ["event", "Events"],
      ["outbound", "Outbound Links"],
      ["download", "Downloads"],
    ],
  },
];

/** filterLabels name the breakdowns whose rows filter the report. */
export const filterLabels: Record<string, string> = {
  page: "Page",
  event: "Event",
  source: "Source",
  referrer: "Referrer",
  medium: "Medium",
  campaign: "Campaign",
  country: "Country",
  device: "Device",
  browser: "Browser",
  os: "Operating System",
  entry: "Entry Page",
  exit: "Exit Page",
};
export const isFilter = (k: string) => k in filterLabels;

let regions: Intl.DisplayNames | undefined;
/** valueLabel writes a breakdown's value. It comes from visitors' browsers,
 * so it is only ever shown as text. */
export function valueLabel(dimension: string, value: string) {
  if (!value)
    return dimension === "source" || dimension === "referrer"
      ? "Direct"
      : dimension === "country"
        ? "Unknown"
        : "Not set";
  if (dimension === "country" && /^[A-Z]{2}$/.test(value)) {
    try {
      regions ??= new Intl.DisplayNames(undefined, { type: "region" });
      return regions.of(value) ?? value;
    } catch {
      return value;
    }
  }
  return value;
}

export const count = (n: number) => n.toLocaleString();

export const percent = (v: number | null) =>
  v === null ? "No data" : `${Math.round(v * 100)}%`;

/** duration writes how long a visit lasts. */
export function duration(s: number | null) {
  if (s === null) return "No data";
  const n = Math.round(s);
  return n < 60 ? `${n} s` : `${Math.floor(n / 60)} min ${n % 60} s`;
}

/** items are the report's numbers as a metric strip shows them. */
export function items(r: Pick<Report, "totals" | "previous">) {
  const t = r.totals,
    p = r.previous;
  const was = (v: string) => (p.visits ? `Was ${v}` : undefined);
  return [
    {
      label: "Visitors",
      value: count(t.visitors),
      detail: was(count(p.visitors)),
    },
    { label: "Visits", value: count(t.visits), detail: was(count(p.visits)) },
    {
      label: "Page Views",
      value: count(t.views),
      detail: was(count(p.views)),
    },
    {
      label: "Bounce Rate",
      value: percent(t.bounce),
      detail: p.bounce === null ? undefined : was(percent(p.bounce)),
    },
    {
      label: "Visit Duration",
      value: duration(t.seconds),
      detail: p.seconds === null ? undefined : was(duration(p.seconds)),
    },
  ];
}

/** Choice is what a report is asked: a period and filters. */
export type Choice = {
  days: string;
  from: string;
  to: string;
  filters: Record<string, string>;
};
export function choiceFrom(q: URLSearchParams): Choice {
  const filters: Record<string, string> = {};
  for (const k of Object.keys(filterLabels)) {
    const v = q.get(k);
    if (v !== null) filters[k] = v;
  }
  return {
    days: q.get("days") ?? "30",
    from: q.get("from") ?? "",
    to: q.get("to") ?? "",
    filters,
  };
}
export function choiceQuery(c: Choice, extra: Record<string, string> = {}) {
  const q = new URLSearchParams();
  if (c.from && c.to) {
    q.set("from", c.from);
    q.set("to", c.to);
  } else q.set("days", c.days);
  for (const [k, v] of Object.entries(c.filters)) q.set(k, v);
  for (const [k, v] of Object.entries(extra)) q.set(k, v);
  return q.toString();
}

export type Route = Choice & { site: string; tab: string };
const base = "#Web%20analytics";
export const isRoute = (hash: string) =>
  hash === base || hash.startsWith(base + "?");
export function routeFrom(hash: string): Route {
  const q = new URLSearchParams(
    isRoute(hash) ? hash.slice(base.length + 1) : "",
  );
  return {
    ...choiceFrom(q),
    site: q.get("site") ?? "",
    tab: q.get("tab") ?? "overview",
  };
}
export function routeHash(r: Route) {
  const q = new URLSearchParams(choiceQuery(r));
  if (q.get("days") === "30") q.delete("days");
  if (r.site) q.set("site", r.site);
  if (r.tab !== "overview") q.set("tab", r.tab);
  const s = q.toString();
  return base + (s ? "?" + s : "");
}

export const newRoute: Route = { ...routeFrom(""), site: "" };

/** matchingSite is the site that counts one of a website's domains: one that
 * names it, or else one of a domain above it. */
export function matchingSite(sites: Site[], domains: string[]) {
  const all = domains.map((d) => d.toLowerCase());
  return (
    sites.find((s) => s.domains.some((d) => all.includes(d))) ??
    sites.find((s) =>
      s.domains.some((d) => all.some((h) => h.endsWith("." + d))),
    )
  );
}

/** snippet is the line a site puts in its pages. */
export const snippet = (
  origin: string,
  s: Pick<Site, "key" | "respectSignals">,
) =>
  `<script defer src="${origin}/hooks/web-analytics/script.js" data-site="${s.key}"${s.respectSignals ? "" : ' data-signals="off"'}></script>`;

export const serverExample = (origin: string, s: Pick<Site, "key">) =>
  `curl ${origin}/hooks/web-analytics/events \\
  -H "Authorization: Bearer $SECRET" -H "Content-Type: application/json" \\
  -d '{"site":"${s.key}","kind":"event","name":"signup","url":"https://www.example.com/welcome","address":"203.0.113.7","userAgent":"…"}'`;

/** listOf turns a field into a list: commas, spaces and lines separate. */
export const listOf = (text: string) => [
  ...new Set(text.split(/[\s,]+/).filter(Boolean)),
];
