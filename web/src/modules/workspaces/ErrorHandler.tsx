import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Siren } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";

type Handled = {
  jobId: string;
  kind: "action" | "flow";
  itemId: string;
  item: string;
  handlerJob?: string;
  state?: string;
  problem?: string;
  at: string;
};
type Handler = {
  actionId: string;
  action: string;
  includeTests: boolean;
  skip: string[];
  owner: string;
  since: string | null;
  version: number;
  recent: Handled[];
};
type Item = { kind: string; id: string; name: string };

const stateTone = (s?: string) =>
  s === "succeeded"
    ? "good"
    : s === "failed" || s === "cancelled"
      ? "bad"
      : "neutral";

// ErrorHandler sets the Action that runs whenever an Action or Flow of the
// workspace fails, and shows the failures it handled lately.
export function ErrorHandler({
  workspaceId,
  owner,
}: {
  workspaceId: string;
  // owner is an instance administrator, who alone may set the handler:
  // it runs with their authority.
  owner: boolean;
}) {
  const base = `/workspaces/${workspaceId}`;
  const [h, setH] = useState<Handler | null>(null),
    [items, setItems] = useState<Item[]>([]),
    [actionId, setActionId] = useState(""),
    [includeTests, setIncludeTests] = useState(false),
    [skip, setSkip] = useState<string[]>([]),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Handler) {
    setH(v);
    setActionId(v.actionId);
    setIncludeTests(v.includeTests);
    setSkip(v.skip);
  }
  useEffect(() => {
    setH(null);
    void api<Handler>(`${base}/error-handler`)
      .then(show)
      .catch((e) => setError(message(e)));
    void api<Item[]>(`${base}/items`)
      .then((list) =>
        setItems(list.filter((i) => i.kind === "action" || i.kind === "flow")),
      )
      .catch(() => {});
  }, [workspaceId]);
  if (!h)
    return (
      <section className="panel" aria-label="Error handler">
        <h3>
          <Siren size={18} />
          Error Handler
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </section>
    );
  function save(e: FormEvent, clear = false) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    void api<Handler>(`${base}/error-handler`, "PUT", {
      actionId: clear ? "" : actionId,
      includeTests,
      skip,
      version: h!.version,
    })
      .then((v) => {
        show(v);
        setNotice(
          clear
            ? "The error handler is off."
            : `${v.action} now runs when an Action or Flow here fails.`,
        );
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  }
  const actions = items.filter((i) => i.kind === "action"),
    candidates = items.filter((i) => i.id !== actionId);
  return (
    <section className="panel error-handler" aria-label="Error handler">
      <h3>
        <Siren size={18} />
        Error Handler
      </h3>
      <p className="muted small">
        An Action of this workspace that runs whenever one of its Actions or
        Flows fails, with the item, the run, who started it and the end of its
        output (<code>workspace</code>, <code>kind</code>, <code>item</code>,{" "}
        <code>itemId</code>, <code>job</code>, <code>startedBy</code>,{" "}
        <code>startedAt</code>, <code>finishedAt</code>, <code>error</code>).
        Flow steps are handled through their Flow; the handler&apos;s own
        failures never start it again. It runs as the administrator who set it.
      </p>
      <p>
        {h.actionId ? (
          <Status tone="good">
            {h.action} handles failures, set by {h.owner}
            {h.since && (
              <>
                {" "}
                <Ago at={h.since} />
              </>
            )}
          </Status>
        ) : (
          <Status tone="neutral">No error handler</Status>
        )}
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {owner ? (
        <form onSubmit={save}>
          <Field label="Handler Action">
            <select
              value={actionId}
              onChange={(e) => setActionId(e.target.value)}
            >
              <option value="">None</option>
              {actions.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={includeTests}
              onChange={(e) => setIncludeTests(e.target.checked)}
            />
            Also handle failed test runs from the editors
          </label>
          {candidates.length > 0 && (
            <fieldset className="error-handler-skip">
              <legend>Leave out</legend>
              <p className="muted small">
                Failures of these items do not start the handler.
              </p>
              <ul>
                {candidates.map((i) => {
                  const key = `${i.kind}:${i.id}`;
                  return (
                    <li key={key}>
                      <label className="check">
                        <input
                          type="checkbox"
                          checked={skip.includes(key)}
                          onChange={(e) =>
                            setSkip(
                              e.target.checked
                                ? [...skip, key]
                                : skip.filter((s) => s !== key),
                            )
                          }
                        />
                        {i.name}
                        <small>{i.kind === "flow" ? "Flow" : "Action"}</small>
                      </label>
                    </li>
                  );
                })}
              </ul>
            </fieldset>
          )}
          <div className="form-actions">
            {h.actionId && (
              <button
                type="button"
                disabled={busy}
                onClick={(e) => save(e, true)}
              >
                Turn Off
              </button>
            )}
            <button type="submit" disabled={busy || !actionId}>
              Save Error Handler
            </button>
          </div>
        </form>
      ) : (
        <p className="muted small">
          Only administrators set the error handler.
        </p>
      )}
      <h4>Recently Handled</h4>
      {h.recent.length === 0 ? (
        <p className="muted">No failures handled yet.</p>
      ) : (
        <TableWrap>
          <table aria-label="Recently handled failures">
            <thead>
              <tr>
                <th scope="col">Failed</th>
                <th scope="col">When</th>
                <th scope="col">Handler run</th>
              </tr>
            </thead>
            <tbody>
              {h.recent.map((f) => (
                <tr key={f.jobId}>
                  <th scope="row">
                    {f.item}
                    <small>
                      {f.kind === "flow" ? "Flow" : "Action"} · execution{" "}
                      <code>{f.jobId.slice(0, 8)}</code>
                    </small>
                  </th>
                  <td>
                    <Ago at={f.at} />
                  </td>
                  <td>
                    {f.handlerJob ? (
                      <Status tone={stateTone(f.state)}>
                        {f.state
                          ? f.state[0].toUpperCase() + f.state.slice(1)
                          : "Unknown"}{" "}
                        · <code>{f.handlerJob.slice(0, 8)}</code>
                      </Status>
                    ) : (
                      <Status tone="bad">{f.problem || "Not started"}</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}
