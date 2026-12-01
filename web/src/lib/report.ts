// Client error reporting: errors the web app did not handle (uncaught
// errors, unhandled promise rejections and render errors an ErrorBoundary
// caught) are sent to Core, which logs them with the request that carried
// them, so they can be found without the browser's console.
//
// What is sent is kept to what explains the error: its message and stack,
// the React component stack, the page (its path and the page's name from
// the address, never a query, an ID or a link's token), the browser and
// the web app's build. Nothing is sent while nobody is signed in, the same
// error is sent once, and at most MAX_REPORTS per page load. A Core without
// the endpoint (404) turns reporting off until the page is loaded again.
// Reporting never throws and never shows anything.

/** CLIENT_ERRORS_PATH is Core's endpoint for reports (POST, signed in,
 * answers 204). */
export const CLIENT_ERRORS_PATH = "/api/client-errors";
/** MAX_REPORTS caps the reports one page load sends. */
export const MAX_REPORTS = 5;

export type ClientError = {
  message: string;
  stack: string;
  component_stack: string;
  url: string;
  user_agent: string;
  app_version: string;
};

type Deps = {
  send: (body: string) => Promise<{ status: number }>;
  signedIn: () => boolean;
  /** location is the page's address, read when an error is reported. */
  location: () => { pathname: string; hash: string };
  userAgent: () => string;
  version: string;
};

const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n) : s);

/** pageOf is the page an error happened on: the path and, from the
 * address's fragment (the app's route), the page's name only. Queries,
 * IDs and tokens (#/shared/run/<token>, #Executions?q=…) are left out. */
export function pageOf(l: { pathname: string; hash: string }): string {
  const page = l.hash.replace(/^#\/?/, "").split(/[/?&]/)[0];
  return l.pathname + (page ? "#" + page : "");
}

/** ignored errors are noise that says nothing about the app: the browser's
 * ResizeObserver warning, cross-origin "Script error." without details,
 * and API refusals (they carry an HTTP status; Core logged them already). */
function ignored(error: unknown, text: string) {
  if (/(^|: )ResizeObserver loop|^Script error\.?$/i.test(text)) return true;
  return (
    typeof error === "object" &&
    error !== null &&
    typeof (error as { status?: unknown }).status === "number"
  );
}

function describe(error: unknown): { message: string; stack: string } {
  if (error === undefined || error === null) return { message: "", stack: "" };
  if (error instanceof Error)
    return {
      message: `${error.name}: ${error.message}`,
      stack: error.stack ?? "",
    };
  if (typeof error === "string") return { message: error, stack: "" };
  try {
    return { message: JSON.stringify(error) ?? String(error), stack: "" };
  } catch {
    return { message: String(error), stack: "" };
  }
}

/** createReporter returns report(error, componentStack?), which sends one
 * report as described above. */
export function createReporter(d: Deps) {
  const seen = new Set<string>();
  let sent = 0,
    off = false;
  return function report(error: unknown, componentStack = "") {
    try {
      if (off || sent >= MAX_REPORTS || !d.signedIn()) return;
      const { message, stack } = describe(error);
      if (!message || ignored(error, message)) return;
      // Identical: the same message from the same place (the stack's top
      // frame), however it was reached.
      const key = message + "\n" + stack.split("\n").slice(0, 2).join("\n");
      if (seen.has(key)) return;
      seen.add(key);
      sent++;
      const body: ClientError = {
        message: clip(message, 2000),
        stack: clip(stack, 8000),
        component_stack: clip(componentStack, 8000),
        url: pageOf(d.location()),
        user_agent: clip(d.userAgent(), 500),
        app_version: d.version,
      };
      void d
        .send(JSON.stringify(body))
        .then((r) => {
          // An older Core has no endpoint: stop asking.
          if (r.status === 404) off = true;
        })
        .catch(() => {});
    } catch {
      /* Reporting must never become an error of its own. */
    }
  };
}

// buildVersion names the web app's build: its bundle's file name, which
// changes with every build (main-<hash> in production).
function buildVersion() {
  try {
    const name = new URL(import.meta.url).pathname.split("/").pop() ?? "";
    return name.replace(/\.[jt]sx?$/, "") || "unknown";
  } catch {
    return "unknown";
  }
}

let signedIn = false;
/** setReportingSignedIn turns reporting on once someone is signed in, and
 * off when they sign out. */
export function setReportingSignedIn(value: boolean) {
  signedIn = value;
}

/** reportError reports an error, as described above. */
export const reportError = createReporter({
  send: (body) =>
    fetch(CLIENT_ERRORS_PATH, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      body,
      // Sent even when the error ends the page (a reload, navigation).
      keepalive: true,
    }),
  signedIn: () => signedIn,
  location: () => location,
  userAgent: () => navigator.userAgent,
  version: buildVersion(),
});

/** installErrorReporting reports uncaught errors and unhandled promise
 * rejections; render errors come from ErrorBoundary. */
export function installErrorReporting() {
  addEventListener("error", (e) => reportError(e.error ?? e.message));
  addEventListener("unhandledrejection", (e) => reportError(e.reason));
}
