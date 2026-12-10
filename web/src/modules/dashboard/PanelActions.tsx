// A panel's Action buttons: each runs an existing Action as the viewer,
// after a confirmation that names the Action and its target. The run goes
// through the Actions API with the viewer's own rights (Actions need an
// administrator) and is audited with the panel it came from. Public
// dashboards and snapshots never render these buttons.
import { useState } from "react";
import { Play } from "lucide-react";
import { api, message } from "../../lib/api";
import { Modal } from "../../components/ui";

export type PanelAction = {
  title?: string;
  action: string;
  arguments?: Record<string, unknown>;
  target?: string;
};

type Loaded = { id: string; name: string; version: number };

// fillArguments fills ${variables} in an Action's argument values.
export function fillArguments(
  args: Record<string, unknown> | undefined,
  fill: (s: string) => string,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(args ?? {}))
    out[k] = typeof v === "string" ? fill(v) : v;
  return out;
}

export default function PanelActions({
  actions,
  dashboardId,
  panelId,
  panelTitle,
  fill,
}: {
  actions: PanelAction[];
  dashboardId: string;
  panelId: string;
  panelTitle: string;
  fill: (s: string) => string;
}) {
  const [pending, setPending] = useState<{
    a: PanelAction;
    loaded?: Loaded;
    error?: string;
    busy?: boolean;
    done?: string;
  } | null>(null);
  const list = actions.filter((a) => a.action);
  if (!list.length) return null;

  async function open(a: PanelAction) {
    setPending({ a, busy: true });
    try {
      const loaded = await api<Loaded>(
        `/api/actions/${encodeURIComponent(a.action)}`,
      );
      setPending({ a, loaded });
    } catch (e) {
      setPending({ a, error: message(e) });
    }
  }

  async function run() {
    if (!pending?.loaded) return;
    const { a, loaded } = pending;
    setPending({ ...pending, busy: true, error: "" });
    try {
      const job = await api<{ id?: string }>(
        `/api/actions/${encodeURIComponent(loaded.id)}/run`,
        "POST",
        {
          version: loaded.version,
          arguments: fillArguments(a.arguments, fill),
          source: `dashboard:${dashboardId}/panel:${panelId}`,
        },
      );
      setPending({ ...pending, busy: false, done: job?.id ?? "" });
    } catch (e) {
      setPending({ ...pending, busy: false, error: message(e) });
    }
  }

  const target = pending?.a.target ? fill(pending.a.target) : "";
  return (
    <>
      {list.map((a, i) => (
        <button
          key={i}
          type="button"
          className="dg-panel-action"
          onClick={() => open(a)}
          aria-label={`${a.title || "Run"}: run an Action from ${panelTitle}`}
        >
          <Play size={13} aria-hidden="true" /> {a.title || "Run"}
        </button>
      ))}
      {pending && (
        <Modal
          title={pending.loaded ? `Run ${pending.loaded.name}?` : "Run Action"}
          role="alertdialog"
          onClose={() => !pending.busy && setPending(null)}
        >
          {pending.error && (
            <p className="error-box" role="alert">
              {/403|forbidden|permission/i.test(pending.error)
                ? "You don't have the rights to run this Action."
                : pending.error}
            </p>
          )}
          {pending.loaded && !pending.done && (
            <p>
              This runs the Action <strong>{pending.loaded.name}</strong>
              {target ? (
                <>
                  {" "}
                  on <strong>{target}</strong>
                </>
              ) : (
                " with its saved arguments"
              )}{" "}
              as you. The run is recorded in the audit log.
            </p>
          )}
          {pending.done !== undefined && (
            <p role="status">
              Started.{" "}
              {pending.done && (
                <a href={`#jobs/${encodeURIComponent(pending.done)}`}>
                  Open the run
                </a>
              )}
            </p>
          )}
          <div className="form-actions">
            <button
              type="button"
              onClick={() => setPending(null)}
              disabled={pending.busy}
            >
              {pending.done !== undefined ? "Close" : "Cancel"}
            </button>
            {pending.loaded && pending.done === undefined && (
              <button
                type="button"
                className="primary"
                onClick={run}
                disabled={pending.busy}
              >
                Run {pending.loaded.name}
              </button>
            )}
          </div>
        </Modal>
      )}
    </>
  );
}
