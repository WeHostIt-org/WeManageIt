import { useEffect, useState, type FormEvent } from "react";
import { Check, GitCompare, RefreshCw } from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  acceptDrift,
  loadDrift,
  reconcileDrift,
  type DriftReport,
} from "./api";
import "./iac.css";

const stateTone: Record<DriftReport["state"], [string, string]> = {
  open: ["Drifted", "warn"],
  accepted: ["Accepted", "neutral"],
  resolved: ["Resolved", "good"],
};

const openRun = (run: string) => {
  location.hash = "IaC%20runs?run=" + encodeURIComponent(run);
};

/** IacDrift lists what environments' scheduled plans (and Ansible checks on
 * their hosts) found to differ from the configuration, to reconcile with a
 * plan and an approved apply, or to accept for a while. */
export default function IacDrift() {
  const [list, setList] = useState<DriftReport[] | null>(null),
    [filter, setFilter] = useState("current"),
    [accepting, setAccepting] = useState<DriftReport | null>(null),
    [error, setError] = useState("");
  async function load(state = filter) {
    try {
      setList(await loadDrift(state));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load(filter);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [filter]);
  async function reconcile(d: DriftReport) {
    try {
      const run = await reconcileDrift(d.id);
      openRun(run.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Drift"
        description="Resources that differ from their configuration, found by each environment's scheduled plan or check."
        action={
          <span className="iac-actions">
            <label className="iac-inline">
              <span>Show</span>
              <select
                aria-label="Show Drift"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              >
                <option value="current">Drifted and Accepted</option>
                <option value="open">Drifted</option>
                <option value="accepted">Accepted</option>
                <option value="resolved">Resolved</option>
                <option value="all">All</option>
              </select>
            </label>
            <button onClick={() => void load()}>
              <RefreshCw size={16} />
              Refresh
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      <p className="help-text">
        Turn on a schedule on an environment to look for drift. Scheduled runs
        only plan or check, never apply. Reconcile starts a plan as you; its
        apply waits for Approvals as any apply does. Accepting stops the alert
        until the date you choose or until what differs changes.
      </p>
      {list === null ? (
        !error && <p className="muted">Loading drift…</p>
      ) : list.length === 0 ? (
        <Empty title="No Drift">
          No environment&apos;s scheduled run found resources that differ from
          the configuration.
        </Empty>
      ) : (
        <TableWrap label="Drift reports">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Environment</th>
                <th scope="col">State</th>
                <th scope="col">What Differs</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((d) => {
                const [label, tone] = stateTone[d.state];
                return (
                  <tr key={d.id}>
                    <td>
                      <strong className="iac-name">
                        {d.project} · {d.environment}
                      </strong>
                      <small className="iac-sub">
                        Found {formatDateTime(d.createdAt)}
                      </small>
                    </td>
                    <td>
                      <Badge tone={tone}>{label}</Badge>
                      {d.state === "accepted" && (
                        <small className="iac-sub">
                          By {d.acceptedBy}
                          {d.acceptedUntil &&
                            ` until ${formatDateTime(d.acceptedUntil)}`}
                          : {d.note}
                        </small>
                      )}
                    </td>
                    <td>
                      <details>
                        <summary>
                          {d.changes === 1
                            ? "1 change"
                            : `${d.changes} changes`}
                        </summary>
                        <ul className="iac-changes">
                          {d.resources.map((r) => (
                            <li key={r}>
                              <code>{r}</code>
                            </li>
                          ))}
                        </ul>
                      </details>
                    </td>
                    <td>
                      <span className="iac-actions">
                        {d.runId && (
                          <button
                            className="link-button"
                            onClick={() => openRun(d.runId)}
                          >
                            Open Run
                          </button>
                        )}
                        {d.state !== "resolved" && (
                          <>
                            <button
                              aria-label={`Reconcile ${d.project} · ${d.environment}`}
                              onClick={() => void reconcile(d)}
                            >
                              <GitCompare size={16} />
                              Reconcile
                            </button>
                            <button
                              aria-label={`Accept the drift of ${d.project} · ${d.environment}`}
                              onClick={() => setAccepting(d)}
                            >
                              <Check size={16} />
                              Accept
                            </button>
                          </>
                        )}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {accepting && (
        <AcceptForm
          drift={accepting}
          onClose={() => setAccepting(null)}
          onSaved={() => {
            setAccepting(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function AcceptForm({
  drift,
  onClose,
  onSaved,
}: {
  drift: DriftReport;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [note, setNote] = useState(""),
    [days, setDays] = useState(14),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await acceptDrift(drift.id, note, days, drift.updatedAt);
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Accept Drift" onClose={onClose}>
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          {drift.project} · {drift.environment}: the alert closes and no new one
          opens for this drift until the date you choose. A drift that changes
          opens again. Needs the Apply Infrastructure Changes right.
        </p>
        <Field label="Why It Is Accepted" required hint="3 to 500 characters.">
          <input
            required
            minLength={3}
            maxLength={500}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <Field label="Days" required hint="1 to 90.">
          <input
            type="number"
            required
            min={1}
            max={90}
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          />
        </Field>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Accept Drift
          </button>
        </div>
      </form>
    </Modal>
  );
}
