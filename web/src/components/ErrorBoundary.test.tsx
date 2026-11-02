import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import ErrorBoundary, {
  ErrorFallback,
  errorDetails,
  isChunkLoadError,
} from "./ErrorBoundary";

function render(error: Error, componentStack?: string) {
  return renderToStaticMarkup(
    <ErrorFallback
      error={error}
      componentStack={componentStack}
      onReset={() => {}}
    />,
  );
}

test("a render error shows the message, the stack and every button", () => {
  const error = new Error("metrics is undefined");
  error.stack =
    "TypeError: metrics is undefined\n    at Metrics (Metrics.tsx:12)";
  const html = render(error, "\n    at Metrics\n    at App");
  assert.match(html, /role="alert"/);
  assert.match(html, /<h2>Something Went Wrong<\/h2>/);
  assert.match(html, /This part of WeManageIt could not be shown\./);
  assert.match(html, /metrics is undefined/);
  assert.match(html, /<summary>Details<\/summary>/);
  assert.match(html, /at Metrics \(Metrics\.tsx:12\)/);
  assert.match(html, /Components:/);
  for (const label of ["Try Again", "Reload Page", "Copy Details"])
    assert.match(html, new RegExp(`>${label}</button>`));
});

test("a stale bundle offers Reload Page and says a new version is out", () => {
  const html = render(
    new TypeError(
      "Failed to fetch dynamically imported module: https://wmi.example/assets/Metrics-1a2b.js",
    ),
  );
  assert.match(html, /<h2>New Version Available<\/h2>/);
  assert.match(html, /WeManageIt was updated since this page was loaded\./);
  assert.match(html, />Reload Page<\/button>/);
  assert.doesNotMatch(html, /Try Again/);
});

test("chunk-load errors are told apart from page bugs in every browser", () => {
  for (const message of [
    "Failed to fetch dynamically imported module: /assets/a.js",
    "error loading dynamically imported module: /assets/a.js",
    "Importing a module script failed.",
    "Unable to preload CSS for /assets/a.css",
  ])
    assert.ok(isChunkLoadError(new TypeError(message)), message);
  const named = new Error("Loading failed");
  named.name = "ChunkLoadError";
  assert.ok(isChunkLoadError(named));
  assert.ok(!isChunkLoadError(new TypeError("x is undefined")));
  assert.ok(!isChunkLoadError("Failed to fetch dynamically imported module"));
});

test("Copy Details carries the error, the page and the component stack", () => {
  const error = new Error("boom");
  error.stack = "Error: boom\n    at Search";
  const text = errorDetails(
    error,
    "\n    at Search",
    "https://wmi.example/#Search",
  );
  assert.match(text, /^Error: boom/);
  assert.match(text, /Page: https:\/\/wmi\.example\/#Search/);
  assert.match(text, /Stack:\nError: boom\n {4}at Search/);
  assert.match(text, /Components:\n {4}at Search/);
});

test("the boundary catches an error and resets when the route changes", () => {
  const error = new Error("boom");
  assert.deepEqual(ErrorBoundary.getDerivedStateFromError(error), {
    error,
    componentStack: undefined,
  });
  const b = new ErrorBoundary({ label: "Page", resetKey: "a", children: null });
  const states: unknown[] = [];
  b.setState = ((s: unknown) => states.push(s)) as typeof b.setState;
  b.state = { error };
  // Same route: the error stays.
  b.componentDidUpdate({ label: "Page", resetKey: "a", children: null });
  assert.equal(states.length, 0);
  // A new route: the boundary clears.
  b.componentDidUpdate({ label: "Page", resetKey: "b", children: null });
  assert.deepEqual(states, [{ error: null, componentStack: undefined }]);
  // Back or Forward clears it too.
  b.onHistory();
  assert.equal(states.length, 2);
});
