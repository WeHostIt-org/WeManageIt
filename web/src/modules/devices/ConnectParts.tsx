import { lazy, Suspense, useState } from "react";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import { pageHash } from "../../lib/workspaces";
import type { ConnectionState } from "../terminals/TerminalView";
import type { Detail } from "./model";

const TerminalView = lazy(() => import("../terminals/TerminalView"));
const FileManager = lazy(() => import("../files/FileManager"));

// TerminalPart is a shell on a Windows computer, as SYSTEM, which
// administrators open.
export function TerminalPart({ d }: { d: Detail }) {
  const [shell, setShell] = useState(""),
    [open, setOpen] = useState<{ id: string } | null>(null),
    [attempt, setAttempt] = useState(0),
    [state, setState] = useState<{ now: ConnectionState; detail?: string }>({
      now: "connecting",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function start() {
    setBusy(true);
    setError("");
    try {
      const t = await api<{ id: string }>("/terminals", "POST", {
        environmentId: d.id,
        target: "server",
        shell,
      });
      setState({ now: "connecting" });
      setAttempt(0);
      setOpen({ id: t.id });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function end() {
    if (
      state.now === "connected" &&
      !(await confirmAction({
        title: `Close the Terminal on “${d.name}”?`,
        body: "What runs in it ends.",
        confirmLabel: "Close Terminal",
        danger: true,
      }))
    )
      return;
    try {
      await api("/terminals/" + open!.id, "DELETE");
      setOpen(null);
    } catch (e) {
      // A session that ended by itself is gone already.
      if (state.now === "connected") setError(message(e));
      else setOpen(null);
    }
  }
  return (
    <section className="panel" aria-label="Terminal">
      <h2>Terminal</h2>
      <ErrorBox error={error} />
      {open ? (
        <>
          <Suspense
            fallback={
              <div className="terminal-host loading">Loading terminal…</div>
            }
          >
            <TerminalView
              key={open.id}
              id={open.id}
              attempt={attempt}
              onState={(now, detail) => setState({ now, detail })}
            />
          </Suspense>
          {(state.now === "closed" || state.now === "ended") && (
            <p className="notice" role="status">
              {state.now === "ended"
                ? "The shell ended."
                : state.detail || "The connection closed."}
            </p>
          )}
          <div className="button-row">
            {state.now === "closed" && (
              <button type="button" onClick={() => setAttempt(attempt + 1)}>
                Reconnect
              </button>
            )}
            <button type="button" className="danger" onClick={() => void end()}>
              Close Terminal
            </button>
          </div>
        </>
      ) : (
        <>
          <p>
            Opens a shell on {d.name} as SYSTEM, which can change everything on
            it. The session is audited, and stays open in{" "}
            <a href={pageHash("Terminals")}>Terminals</a> when you leave this
            page.
          </p>
          <Field label="Shell">
            <select value={shell} onChange={(e) => setShell(e.target.value)}>
              <option value="">Windows PowerShell</option>
              <option value="pwsh">PowerShell 7, When Installed</option>
              <option value="cmd">Command Prompt</option>
            </select>
          </Field>
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() => void start()}
          >
            {busy ? "Opening…" : "Open Terminal"}
          </button>
        </>
      )}
    </section>
  );
}

export function FilesPart({ d }: { d: Detail }) {
  return (
    <Suspense fallback={<p className="muted">Loading files…</p>}>
      <FileManager key={d.id} environment={d.id} environmentName={d.name} />
    </Suspense>
  );
}
