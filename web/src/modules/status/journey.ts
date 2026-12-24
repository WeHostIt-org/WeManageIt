// Journeys: monitors whose check is a list of steps (docs/JOURNEYS.md).
// What the editor and the Runs tab read and write.

export type SaveRule = {
  name: string;
  from: string;
  expr: string;
  attribute?: string;
};
export type ExpectRule = {
  from: string;
  expr?: string;
  attribute?: string;
  operator: string;
  value?: string;
};
export type Step = {
  name: string;
  timeoutMs?: number;
  retries?: number;
  method?: string;
  url?: string;
  headers?: Record<string, string>;
  body?: string;
  bodyEncoding?: string;
  acceptedStatusCodes?: string[];
  noRedirects?: boolean;
  save?: SaveRule[];
  expects?: ExpectRule[];
  action?: string;
  selector?: string;
  value?: string;
};
export type JourneyCredential = {
  name: string;
  workspaceId: string;
  credentialId: string;
  field: string;
  userId?: string;
};
export type Journey = {
  steps: Step[];
  hosts?: string[];
  // Stored secrets are never read back: a stored one has an empty value,
  // and saving it empty keeps it.
  secrets?: Record<string, string>;
  credentials?: JourneyCredential[];
  screenshot?: boolean;
  screenshotDays?: number;
};

export type StepResult = {
  name: string;
  state: "passed" | "failed" | "skipped";
  startMs: number;
  durationMs: number;
  status?: number;
  message?: string;
  tries?: number;
  dnsMs?: number;
  connectMs?: number;
  tlsMs?: number;
  waitMs?: number;
  receiveMs?: number;
  bytes?: number;
};
export type PageRequest = {
  method: string;
  url: string;
  type: string;
  status?: number;
  startMs: number;
  durationMs: number;
  bytes?: number;
  error?: string;
};
export type JourneyRun = {
  id: string;
  at: string;
  vantage: string;
  vantageName: string;
  up: boolean;
  latencyMs: number;
  message: string;
  late: boolean;
  steps: StepResult[];
  screenshot: boolean;
  requests?: PageRequest[];
  console?: string[];
  blocked?: string[];
};
export type JourneyRuns = { latest: JourneyRun[]; runs: JourneyRun[] };

export const journeyTypes = ["journey", "browser-journey"];
export const isJourney = (type: string) => journeyTypes.includes(type);
/** leastInterval is the shortest interval a type may have, in seconds. */
export const leastInterval = (type: string) =>
  type === "journey" ? 60 : type === "browser-journey" ? 300 : 20;

export const actions: [string, string][] = [
  ["open", "Open an Address"],
  ["click", "Click"],
  ["fill", "Fill In"],
  ["select", "Choose an Option"],
  ["press", "Press a Key"],
  ["wait", "Wait for an Element"],
  ["check", "Check the Page"],
];
export const keys = [
  "Enter",
  "Tab",
  "Escape",
  "Backspace",
  "ArrowDown",
  "ArrowUp",
  "ArrowLeft",
  "ArrowRight",
];
/** needsElement says whether an action works on an element. */
export const needsElement = (action = "open") =>
  ["click", "fill", "select", "wait"].includes(action);

const sources: Record<string, string> = {
  status: "Status Code",
  duration: "Duration (ms)",
  header: "Header",
  cookie: "Cookie",
  body: "Whole Answer",
  json: "JSON Path",
  regex: "Pattern",
  css: "Page Element",
  url: "Address",
  title: "Page Title",
};
const named = (list: string[]): [string, string][] =>
  list.map((id) => [id, sources[id]]);
export const saveSources = (browser: boolean) =>
  named(
    browser
      ? ["css", "cookie", "url", "regex"]
      : ["json", "header", "cookie", "css", "regex"],
  );
export const expectSources = (browser: boolean) =>
  named(
    browser
      ? ["css", "title", "url", "status", "cookie", "regex", "duration"]
      : [
          "status",
          "json",
          "header",
          "body",
          "css",
          "cookie",
          "regex",
          "duration",
        ],
  );
/** exprLabel names what a source needs, or is empty when it needs
 * nothing. */
export const exprLabel = (from: string) =>
  ({
    header: "Header Name",
    cookie: "Cookie Name",
    json: "Path",
    regex: "Pattern",
    css: "CSS Selector",
  })[from] ?? "";
export const exprExample = (from: string) =>
  ({
    header: "Location",
    cookie: "session",
    json: "data.items[0].id",
    regex: "order-(\\d+)",
    css: "input[name=csrf]",
  })[from] ?? "";

export const operators: [string, string][] = [
  ["==", "Equals"],
  ["!=", "Differs From"],
  ["contains", "Contains"],
  ["not_contains", "Does Not Contain"],
  ["matches", "Matches Pattern"],
  ["exists", "Exists"],
  ["missing", "Is Missing"],
  ["<", "Less Than"],
  ["<=", "At Most"],
  [">", "More Than"],
  [">=", "At Least"],
  ["starts_with", "Starts With"],
  ["ends_with", "Ends With"],
];
export const needsValue = (operator: string) =>
  operator !== "exists" && operator !== "missing";

export const blankStep = (browser: boolean, n = 1): Step =>
  browser
    ? { name: `Step ${n}`, action: "open", url: "" }
    : { name: `Step ${n}`, method: "GET", url: "" };

/** journeyOf reads a spec's journey, with a first step to fill in. */
export function journeyOf(
  spec: Record<string, unknown>,
  browser: boolean,
): Journey {
  const j = spec.journey as Journey | undefined;
  return j?.steps?.length ? j : { ...j, steps: [blankStep(browser)] };
}

/** forType fits steps to the type picked: what the other type does with a
 * step has no meaning here, and Core refuses it. */
export function forType(j: Journey, browser: boolean): Journey {
  return {
    ...j,
    ...(browser ? {} : { screenshot: undefined, screenshotDays: undefined }),
    steps: j.steps.map((s, i) => {
      const { name, url, timeoutMs, retries } = s;
      const fits = browser ? !!s.action : !s.action;
      return fits
        ? s
        : { ...blankStep(browser, i + 1), name, url, timeoutMs, retries };
    }),
  };
}

const prefix = "journey.secrets.";
/** storedSecrets are the names of a monitor's stored journey secrets. */
export const storedSecrets = (secrets: string[]) =>
  secrets
    .filter((s) => s.startsWith(prefix))
    .map((s) => s.slice(prefix.length));

/** secretRows are the secrets the editor shows: those typed or kept, or at
 * first the stored ones with an empty value. */
export const secretRows = (
  j: Journey,
  stored: string[],
): Record<string, string> =>
  j.secrets ?? Object.fromEntries(stored.map((n) => [n, ""]));

export function move<T>(list: T[], from: number, to: number): T[] {
  if (to < 0 || to >= list.length) return list;
  const out = [...list];
  out.splice(to, 0, ...out.splice(from, 1));
  return out;
}

/** headerText and headersFrom write headers one per line. */
export const headerText = (h?: Record<string, string>) =>
  Object.entries(h ?? {})
    .map(([k, v]) => `${k}: ${v}`)
    .join("\n");
export function headersFrom(text: string): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const i = line.indexOf(":");
    if (i > 0) out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return Object.keys(out).length ? out : undefined;
}

/** firstHost is where a journey starts, for lists. */
export function firstHost(j?: Journey): string {
  for (const s of j?.steps ?? []) {
    const m = /^https?:\/\/([^/?#{]+)/i.exec(s.url ?? "");
    if (m) return m[1];
  }
  return "";
}

/** bars places things on one time line, in percent. */
export function bars(
  items: { startMs: number; durationMs: number }[],
): { left: number; width: number }[] {
  const end = Math.max(1, ...items.map((s) => s.startMs + s.durationMs));
  return items.map((s) => {
    const left = Math.min(99, (100 * s.startMs) / end);
    return {
      left,
      width: Math.min(100 - left, Math.max(1, (100 * s.durationMs) / end)),
    };
  });
}

/** timing says where a request's time went. */
export const timing = (s: StepResult) =>
  (
    [
      ["DNS", s.dnsMs],
      ["connect", s.connectMs],
      ["TLS", s.tlsMs],
      ["wait", s.waitMs],
      ["receive", s.receiveMs],
    ] as [string, number | undefined][]
  )
    .filter(([, v]) => v)
    .map(([k, v]) => `${k} ${v} ms`)
    .join(", ");

/** failedAt names the step a run stopped at. */
export const failedAt = (r: JourneyRun) =>
  r.steps.find((s) => s.state === "failed")?.name ?? "";
