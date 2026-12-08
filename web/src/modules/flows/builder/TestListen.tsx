import { useEffect, useState } from "react";
import { Copy, ExternalLink, Radio, Square } from "lucide-react";
import { message } from "../../../lib/api";
import type { GraphNode } from "./graph";
import {
  absolute,
  curlFor,
  left,
  startListening,
  stopListening,
  useListens,
  type Listen,
} from "./listen";
import { poll } from "../../../lib/poll";
import { HelpTip } from "../../../components/HelpTip";

// ListenButton starts listening for a test event on a Webhook or Form
// node; a Flow with unsaved changes is saved first, so the node's route
// matches the editor.
export function ListenButton({
  flowId,
  node,
  dirty,
  onSaveFirst,
}: {
  flowId?: string;
  node: GraphNode;
  dirty: boolean;
  onSaveFirst?: () => Promise<string | undefined>;
}) {
  const listen = useListens(flowId)[node.id];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const form = node.type === "trigger.form";
  const save = (dirty || !flowId) && !!onSaveFirst;
  if (listen?.state === "listening")
    return (
      <button
        type="button"
        onClick={() => stopListening(listen.flowId, listen.nodeId)}
      >
        <Square size={14} /> Stop Listening
      </button>
    );
  async function go() {
    setBusy(true);
    setError("");
    // The test form's tab opens now, while this is still a click, and
    // goes to its address once listening has started.
    const tab = form ? window.open("about:blank", "_blank") : null;
    try {
      const id = save ? await onSaveFirst!() : flowId;
      if (!id) {
        tab?.close();
        return;
      }
      const url = await startListening(id, node.id);
      if (tab) {
        tab.opener = null;
        tab.location.href = absolute(url);
      }
    } catch (e) {
      tab?.close();
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <button
        type="button"
        className="nd-listen"
        disabled={busy || (!flowId && !onSaveFirst)}
        title={
          form
            ? "Open the test form; its first submission is pinned on this node, and no run starts"
            : "Keep the next request to the test URL as this node's item, pinned; no run starts"
        }
        onClick={() => void go()}
      >
        <Radio size={14} />{" "}
        {busy
          ? "Starting…"
          : (save ? "Save and " : "") +
            (form
              ? "Open Test Form"
              : save
                ? "Listen"
                : "Listen for Test Event")}
      </button>
      {error && (
        <span className="error small" role="alert">
          {error}
        </span>
      )}
    </>
  );
}

// ListenCard shows a listen in progress: the test address to copy, how to
// call it, and the time left; then what came of it.
export function ListenCard({
  flowId,
  node,
}: {
  flowId?: string;
  node: GraphNode;
}) {
  const l = useListens(flowId)[node.id];
  const [now, setNow] = useState(Date.now());
  const [copied, setCopied] = useState("");
  useEffect(() => {
    if (l?.state !== "listening") return;
    return poll(() => setNow(Date.now()), 1000);
  }, [l?.state]);
  if (!l) return null;
  const form = node.type === "trigger.form";
  const url = absolute(l.testUrl);
  const copy = (what: string, text: string) => {
    void navigator.clipboard?.writeText(text);
    setCopied(what);
    setTimeout(() => setCopied(""), 1500);
  };
  const close = () => stopListening(l.flowId, l.nodeId);
  if (l.state === "received")
    return (
      <div className="nd-listen-card done" role="status">
        <span>
          <strong>
            {form ? "Test submission received" : "Test event received"}
          </strong>{" "}
          and pinned on this node. Save the Flow to keep it.
        </span>
        <button type="button" className="ghost" onClick={close}>
          Dismiss
        </button>
      </div>
    );
  if (l.state !== "listening")
    return (
      <div className="nd-listen-card ended" role="status">
        <span>
          {l.state === "expired"
            ? `No test ${form ? "submission" : "event"} arrived in time.`
            : (l.error ?? "Listening stopped.")}
        </span>
        <button type="button" className="ghost" onClick={close}>
          Dismiss
        </button>
      </div>
    );
  const total = 120000;
  const share = Math.max(0, Math.min(1, (l.expiresAt - now) / total));
  const method = String(node.parameters?.method ?? "POST");
  const auth = String(node.parameters?.auth ?? "token");
  const curl = curlFor(url, method, auth);
  return (
    <div className="nd-listen-card" role="status" aria-live="polite">
      <div className="nd-listen-head">
        <span className="nd-pulse" aria-hidden="true" />
        <strong>
          {form ? "Waiting for a test submission" : "Waiting for a test event"}
        </strong>
        <span className="muted small">{left(l.expiresAt, now)} left</span>
      </div>
      <div
        className="nd-listen-meter"
        role="progressbar"
        aria-label="Time left"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(share * 100)}
      >
        <i style={{ transform: `scaleX(${share})` }} />
      </div>
      <label className="field">
        <span>{form ? "Test form" : "Test URL"}</span>
        <span className="nd-listen-url">
          <input className="mono" readOnly value={url} />
          <button type="button" onClick={() => copy("url", url)}>
            <Copy size={14} /> {copied === "url" ? "Copied" : "Copy"}
          </button>
          {form && (
            <a
              className="button"
              href={url}
              target="_blank"
              rel="noopener noreferrer"
            >
              <ExternalLink size={14} /> Open
            </a>
          )}
        </span>
      </label>
      {form ? (
        <HelpTip doc="flows.builder" className="small muted">
          The first submission of the test form is kept as this node's item; it
          starts no run.
        </HelpTip>
      ) : (
        <>
          <p className="small muted">
            Send <strong>{method.toUpperCase()}</strong>
            {authHint(auth)}.{" "}
            <HelpTip as="span" doc="flows.builder">
              The first request is kept as this node's item; it starts no run.
            </HelpTip>
          </p>
          <pre className="nd-listen-curl mono">{curl}</pre>
          <span className="nd-listen-actions">
            <button type="button" onClick={() => copy("curl", curl)}>
              <Copy size={14} /> {copied === "curl" ? "Copied" : "Copy cURL"}
            </button>
            <span className="muted small">
              The token is never filled in here.
            </span>
          </span>
        </>
      )}
    </div>
  );
}

function authHint(auth: string) {
  switch (auth) {
    case "token":
      return " with a webhook token (Bearer)";
    case "signature":
      return " signed with the route's secret";
    case "user":
      return " as a signed-in user";
    default:
      return "";
  }
}

export type { Listen };
