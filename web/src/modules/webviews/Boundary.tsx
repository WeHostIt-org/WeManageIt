import { Component, type ErrorInfo, type ReactNode } from "react";
import { AlertTriangle, RotateCw } from "lucide-react";

// Boundary keeps a failure in Web views where it happened: a page or one
// tile shows what went wrong with Retry, and the rest of WeManageIt keeps
// working instead of going blank.
export default class Boundary extends Component<
  { label: string; compact?: boolean; children: ReactNode },
  { error: Error | null }
> {
  state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(
      `Web views: ${this.props.label} failed`,
      error,
      info.componentStack,
    );
  }
  render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    return (
      <div
        className={"wv-crash" + (this.props.compact ? " compact" : "")}
        role="alert"
      >
        <span className="wv-fallback-icon" aria-hidden="true">
          <AlertTriangle size={20} />
        </span>
        <h4>{this.props.label} could not be shown</h4>
        <p>Something went wrong while drawing it. Retry, or reload the page.</p>
        {error.message && (
          <details>
            <summary>Details</summary>
            <code>{error.message}</code>
          </details>
        )}
        <button type="button" onClick={() => this.setState({ error: null })}>
          <RotateCw size={16} aria-hidden="true" />
          Retry
        </button>
      </div>
    );
  }
}
