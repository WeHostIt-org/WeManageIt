import { Component, useState, type ErrorInfo, type ReactNode } from "react";
import { AlertTriangle, Copy, RefreshCw, RotateCw } from "lucide-react";
import { reportError } from "../lib/report";
import { currentEdition } from "../lib/edition";

// ErrorBoundary keeps a render error where it happened: the broken page,
// dialog or shell shows what went wrong with Try Again, and everything
// around it keeps working instead of going blank. Errors go to the console
// and, while someone is signed in, to Core (lib/report.ts).

// isChunkLoadError tells a stale bundle after a deploy (the lazily loaded
// file of a page no longer exists) from a bug in the page itself. Browsers
// word the failed dynamic import differently.
export function isChunkLoadError(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  return (
    error.name === "ChunkLoadError" ||
    /Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed|Unable to preload CSS|Loading (CSS )?chunk [^ ]+ failed/i.test(
      error.message,
    )
  );
}

// errorDetails is what Copy Details puts on the clipboard: enough for a bug
// report without opening the browser console.
export function errorDetails(
  error: Error,
  componentStack?: string,
  where = typeof location === "undefined" ? "" : location.href,
): string {
  return [
    `${error.name}: ${error.message}`,
    where && `Page: ${where}`,
    typeof navigator !== "undefined" && `Browser: ${navigator.userAgent}`,
    error.stack && `\nStack:\n${error.stack}`,
    componentStack && `\nComponents:${componentStack}`,
  ]
    .filter(Boolean)
    .join("\n");
}

type Props = {
  // label names what failed in the console, e.g. "Page" or "Dialog".
  label: string;
  // resetKey clears the error when it changes, e.g. on navigation.
  resetKey?: unknown;
  // compact suits a dialog body or a panel rather than a whole page.
  compact?: boolean;
  children: ReactNode;
};
type State = { error: Error | null; componentStack?: string };

export default class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };
  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error, componentStack: undefined };
  }
  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(
      `WeManageIt: ${this.props.label} failed to render`,
      error,
      info.componentStack,
    );
    reportError(error, info.componentStack ?? "");
    this.setState({ componentStack: info.componentStack ?? undefined });
  }
  componentDidUpdate(prev: Props) {
    if (this.state.error && !Object.is(prev.resetKey, this.props.resetKey))
      this.reset();
  }
  componentDidMount() {
    // Back and Forward also recover, for boundaries without a resetKey.
    addEventListener("popstate", this.onHistory);
  }
  componentWillUnmount() {
    removeEventListener("popstate", this.onHistory);
  }
  onHistory = () => {
    if (this.state.error) this.reset();
  };
  reset = () => this.setState({ error: null, componentStack: undefined });
  render() {
    const { error, componentStack } = this.state;
    if (!error) return this.props.children;
    return (
      <ErrorFallback
        error={error}
        componentStack={componentStack}
        compact={this.props.compact}
        onReset={this.reset}
      />
    );
  }
}

export function ErrorFallback({
  error,
  componentStack,
  compact,
  onReset,
  onReload = () => location.reload(),
}: {
  error: Error;
  componentStack?: string;
  compact?: boolean;
  onReset: () => void;
  onReload?: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const stale = isChunkLoadError(error);
  const details = [error.stack || `${error.name}: ${error.message}`];
  if (componentStack) details.push(`Components:${componentStack}`);
  async function copy() {
    try {
      await navigator.clipboard.writeText(errorDetails(error, componentStack));
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }
  return (
    <section
      className={"error-fallback" + (compact ? " compact" : "")}
      role="alert"
    >
      <span className="error-fallback-icon" aria-hidden="true">
        {stale ? <RefreshCw size={22} /> : <AlertTriangle size={22} />}
      </span>
      <h2>{stale ? "New Version Available" : "Something Went Wrong"}</h2>
      <p>
        {stale
          ? `${currentEdition().product} was updated since this page was loaded. Reload the page to get the new version.`
          : `This part of ${currentEdition().product} could not be shown. Try again, or reload the page if it keeps happening.`}
      </p>
      {!stale && <p className="error-fallback-message">{error.message}</p>}
      <details>
        <summary>Details</summary>
        <pre>{details.join("\n\n")}</pre>
      </details>
      <div className="button-row">
        {stale ? (
          <button type="button" className="primary" onClick={onReload}>
            <RefreshCw size={16} aria-hidden="true" />
            Reload Page
          </button>
        ) : (
          <>
            <button type="button" className="primary" onClick={onReset}>
              <RotateCw size={16} aria-hidden="true" />
              Try Again
            </button>
            <button type="button" onClick={onReload}>
              <RefreshCw size={16} aria-hidden="true" />
              Reload Page
            </button>
          </>
        )}
        <button type="button" onClick={() => void copy()}>
          <Copy size={16} aria-hidden="true" />
          {copied ? "Copied" : "Copy Details"}
        </button>
      </div>
      <span className="sr-only" role="status">
        {copied ? "Details copied to the clipboard." : ""}
      </span>
    </section>
  );
}
