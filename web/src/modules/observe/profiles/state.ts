// The Profiles page's state, all of it in the address
// (#observe/profiles?service=&type=&f=&from=&to=&mode=&bf=&bt=&cf=&ct=&spans=&q=)
// so a copied link reopens the same view, and the links other pages make
// into it. Pure, for unit tests.
import type { Range } from "../pages/api";

export type Pair = [string, string];

export type ProfilesState = {
  service: string;
  // A profile type id; empty picks the first (CPU when present).
  type: string;
  // Label filters besides service_name, such as wmi_environment.
  filters: Pair[];
  range: Range;
  mode: "single" | "diff";
  // Diff sides; null picks the default (before and after the last deploy
  // for a Stack, otherwise the two halves of the range).
  baseline: Range | null;
  comparison: Range | null;
  // Span IDs to narrow to (needs the SDK's span profiles).
  spans: string[];
  q: string;
};

export const emptyState: ProfilesState = {
  service: "",
  type: "",
  filters: [],
  range: { from: "now-1h", to: "now" },
  mode: "single",
  baseline: null,
  comparison: null,
  spans: [],
  q: "",
};

const quote = (s: string) => JSON.stringify(s);

// selectorOf builds a label selector; empty when it selects everything.
export function selectorOf(service: string, filters: Pair[]): string {
  const parts = [
    ...(service ? [`service_name=${quote(service)}`] : []),
    ...filters
      .filter(([k, v]) => k.trim() && v !== "" && k.trim() !== "service_name")
      .map(([k, v]) => `${k.trim()}=${quote(v)}`),
  ];
  return parts.length ? `{${parts.join(", ")}}` : "";
}

// parseSelector reads a simple selector ({a="b", c="d"}) back into pairs;
// other matchers (=~, !=) are not read.
export function parseSelector(sel: string): Pair[] {
  const out: Pair[] = [];
  const re = /([A-Za-z_][\w.]*)\s*=\s*"((?:[^"\\]|\\.)*)"/g;
  for (let m = re.exec(sel); m; m = re.exec(sel)) {
    let v = m[2];
    try {
      v = JSON.parse(`"${m[2]}"`);
    } catch {
      /* Kept as written. */
    }
    out.push([m[1], v]);
  }
  return out;
}

export function profilesHash(s: Partial<ProfilesState>): string {
  const p = new URLSearchParams();
  if (s.service) p.set("service", s.service);
  if (s.type) p.set("type", s.type);
  const f = (s.filters ?? []).filter(([k]) => k.trim());
  if (f.length) p.set("f", JSON.stringify(f));
  if (s.range) {
    p.set("from", s.range.from);
    p.set("to", s.range.to);
  }
  if (s.mode === "diff") {
    p.set("mode", "diff");
    if (s.baseline) {
      p.set("bf", s.baseline.from);
      p.set("bt", s.baseline.to);
    }
    if (s.comparison) {
      p.set("cf", s.comparison.from);
      p.set("ct", s.comparison.to);
    }
  }
  if (s.spans?.length) p.set("spans", s.spans.join(","));
  if (s.q) p.set("q", s.q);
  const qs = p.toString();
  return "#observe/profiles" + (qs ? "?" + qs : "");
}

export function parseProfilesHash(p: URLSearchParams): ProfilesState {
  let filters: Pair[] = [];
  try {
    const f = JSON.parse(p.get("f") ?? "[]");
    if (Array.isArray(f))
      filters = f
        .filter((x) => Array.isArray(x) && x.length === 2)
        .map(([k, v]) => [String(k), String(v)]);
  } catch {
    filters = [];
  }
  const side = (a: string, b: string): Range | null =>
    p.get(a) && p.get(b) ? { from: p.get(a)!, to: p.get(b)! } : null;
  return {
    service: p.get("service") ?? "",
    type: p.get("type") ?? "",
    filters,
    range: { from: p.get("from") || "now-1h", to: p.get("to") || "now" },
    mode: p.get("mode") === "diff" ? "diff" : "single",
    baseline: side("bf", "bt"),
    comparison: side("cf", "ct"),
    spans: (p.get("spans") ?? "")
      .split(",")
      .map((x) => x.trim())
      .filter((x) => /^[0-9a-fA-F]{1,32}$/.test(x)),
    q: p.get("q") ?? "",
  };
}

// objectFilters are the labels that scope profiles to a Server, Stack or
// container (Core stamps wmi_environment; eBPF and container scrapes add
// compose_project and container).
export function objectFilters(r: {
  environment: string;
  stack?: string;
  container?: string;
}): Pair[] {
  return [
    ["wmi_environment", r.environment],
    ...(r.stack ? ([["compose_project", r.stack]] as Pair[]) : []),
    ...(r.container ? ([["container", r.container]] as Pair[]) : []),
  ];
}

const minute = 60_000;

// defaultDiff picks the two sides of a diff in an absolute range: before
// and after the last deploy in it (as long on each side as the time since
// the deploy allows, 5 minutes to an hour), or else its two halves.
export function defaultDiff(
  r: { from: number; to: number },
  deploys: number[],
  now = Date.now(),
): { baseline: Range; comparison: Range; deploy: number | null } {
  const end = Math.min(r.to, now);
  const last = deploys
    .filter((t) => t > r.from && t < end)
    .sort((a, b) => b - a)[0];
  const ms = (n: number) => String(Math.round(n));
  if (last !== undefined) {
    const d = Math.min(
      60 * minute,
      Math.max(5 * minute, end - last),
      last - r.from,
    );
    return {
      baseline: { from: ms(last - d), to: ms(last) },
      comparison: { from: ms(last), to: ms(Math.min(end, last + d)) },
      deploy: last,
    };
  }
  const mid = r.from + (end - r.from) / 2;
  return {
    baseline: { from: ms(r.from), to: ms(mid) },
    comparison: { from: ms(mid), to: ms(end) },
    deploy: null,
  };
}
