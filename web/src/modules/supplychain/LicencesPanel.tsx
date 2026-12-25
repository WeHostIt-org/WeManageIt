import { useState, type FormEvent } from "react";
import { Download, Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import {
  dayFrom,
  verdictLabels,
  verdictTones,
  type LicenceException,
  type LicenceReport,
  type Verdict,
} from "./model";

// LicencesPanel shows which licences what runs brings, against the lists in
// the settings, and the exceptions to them.
export default function LicencesPanel({
  admin,
  onChanged,
}: {
  admin: boolean;
  onChanged: () => void;
}) {
  const [verdict, setVerdict] = useState<Verdict | "">("");
  const report = useList<LicenceReport>(
      "/supply-chain/licences" + (verdict && "?verdict=" + verdict),
      { isEmpty: (r) => r.rows.length === 0 },
    ),
    exceptions = useList<LicenceException[]>(
      "/supply-chain/licence-exceptions",
    );
  const [adding, setAdding] = useState<{
      component: string;
      licence: string;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
      void report.retry();
      void exceptions.retry();
      onChanged();
    }
  }
  const counts = report.data?.counts;
  const add = admin && (
    <button
      type="button"
      onClick={() => {
        setError("");
        setAdding({ component: "", licence: "" });
      }}
    >
      <Plus size={16} aria-hidden="true" />
      Add Exception
    </button>
  );
  return (
    <>
      {!adding && <ErrorBox error={error} />}
      {adding && (
        <ExceptionDialog
          start={adding}
          busy={busy}
          error={error}
          onClose={() => setAdding(null)}
          onSave={async (body) => {
            if (
              await act(() =>
                api("/supply-chain/licence-exceptions", "POST", body),
              )
            )
              setAdding(null);
          }}
        />
      )}
      <p className="notice" role="note">
        This shows what component lists say. It is not legal advice.
      </p>
      <div className="toolbar">
        <select
          aria-label="Show licences"
          value={verdict}
          onChange={(e) => setVerdict(e.target.value as Verdict | "")}
        >
          <option value="">Needs Attention</option>
          {(Object.keys(verdictLabels) as Verdict[]).map((v) => (
            <option key={v} value={v}>
              {verdictLabels[v]}
              {counts && ` (${counts[v]})`}
            </option>
          ))}
        </select>
        <a className="button" href="/api/supply-chain/licences/export" download>
          <Download size={16} aria-hidden="true" />
          Export CSV
        </a>
      </div>
      <ListState
        read={report}
        loading="Loading licences"
        empty={
          <Empty
            title={verdict ? "No Components" : "Nothing Needs Attention"}
            action={
              verdict ? (
                <button type="button" onClick={() => setVerdict("")}>
                  Clear Filters
                </button>
              ) : undefined
            }
          >
            {verdict
              ? "No component that runs has this verdict."
              : "Every licence found is allowed. Images without a component list are not covered."}
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Licences">
            <thead>
              <tr>
                <th>COMPONENT</th>
                <th>LICENCE</th>
                <th>VERDICT</th>
                <th>USED BY</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {report.data?.rows.map((r) => (
                <tr key={r.name + r.version + r.purl + r.licences.join()}>
                  <td>
                    <strong>
                      {r.name} {r.version}
                    </strong>
                    <small className="mono">{r.purl}</small>
                  </td>
                  <td>{r.licences.join(", ") || "Not named"}</td>
                  <td>
                    <Badge tone={verdictTones[r.verdict]}>
                      {verdictLabels[r.verdict]}
                    </Badge>
                    {r.until && <small>until {formatDate(r.until)}</small>}
                  </td>
                  <td>
                    {r.uses.slice(0, 3).join(", ")}
                    <small>
                      {r.servers} {r.servers === 1 ? "Server" : "Servers"}
                    </small>
                  </td>
                  <td>
                    {admin &&
                      r.verdict !== "allowed" &&
                      r.verdict !== "excepted" && (
                        <ActionGroup
                          target={r.name}
                          main={[
                            {
                              label: "Add Exception",
                              onSelect: () => {
                                setError("");
                                setAdding({
                                  component: r.name,
                                  licence: r.licences.join(" AND ") || "*",
                                });
                              },
                            },
                          ]}
                        />
                      )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        {!!report.data?.more && (
          <p className="muted">
            {report.data.more} more are in the exported file.
          </p>
        )}
      </ListState>
      <section className="panel" aria-label="Exceptions">
        <div className="panel-heading">
          <h2>Exceptions</h2>
          {!!exceptions.data?.length && add}
        </div>
        <ListState
          read={exceptions}
          loading="Loading exceptions"
          empty={
            <Empty title="No Exceptions" action={add || undefined}>
              Accept a licence for a component, with a reason and an end.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Exceptions">
              <thead>
                <tr>
                  <th>COMPONENT</th>
                  <th>REASON</th>
                  <th>UNTIL</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {exceptions.data?.map((x) => (
                  <tr key={x.id}>
                    <td>
                      <strong>{x.component}</strong>
                      <small>{x.licence}</small>
                    </td>
                    <td>
                      {x.reason}
                      <small>
                        {x.createdBy}, {formatDate(x.createdAt)}
                      </small>
                    </td>
                    <td>
                      {x.expired ? (
                        <Badge>Ended</Badge>
                      ) : (
                        formatDate(x.expiresAt)
                      )}
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={x.component}
                          main={[
                            {
                              label: "End Exception",
                              disabled: busy,
                              onSelect: () =>
                                void act(() =>
                                  api(
                                    "/supply-chain/licence-exceptions/" + x.id,
                                    "DELETE",
                                  ),
                                ),
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </section>
    </>
  );
}

function ExceptionDialog({
  start,
  busy,
  error,
  onClose,
  onSave,
}: {
  start: { component: string; licence: string };
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (b: {
    component: string;
    licence: string;
    reason: string;
    expiresAt: string;
  }) => void;
}) {
  const [b, setBody] = useState({ ...start, reason: "", until: dayFrom(180) });
  return (
    <Modal title="Add Licence Exception" onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSave({
            component: b.component,
            licence: b.licence,
            reason: b.reason,
            expiresAt: new Date(b.until + "T23:59:59").toISOString(),
          });
        }}
      >
        <ErrorBox error={error} />
        <Field label="Component" hint="* stands for anything">
          <input
            required
            maxLength={300}
            value={b.component}
            onChange={(e) => setBody({ ...b, component: e.target.value })}
          />
        </Field>
        <Field label="Licence" hint="* stands for anything">
          <input
            required
            maxLength={300}
            value={b.licence}
            onChange={(e) => setBody({ ...b, licence: e.target.value })}
          />
        </Field>
        <Field label="Reason">
          <textarea
            required
            rows={3}
            maxLength={1000}
            value={b.reason}
            onChange={(e) => setBody({ ...b, reason: e.target.value })}
          />
        </Field>
        <Field label="Until">
          <input
            required
            type="date"
            min={dayFrom(1)}
            max={dayFrom(729)}
            value={b.until}
            onChange={(e) => setBody({ ...b, until: e.target.value })}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Add Exception
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
