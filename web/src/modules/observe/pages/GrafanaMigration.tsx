// Grafana migration (#observe/migration): administrators read a Grafana
// instance with a service account token, map its data sources to this
// instance's, choose what to bring over and apply. The token is sealed on
// Core and never shown again.
import { useEffect, useState, type FormEvent } from "react";
import { api, message, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox, Field } from "../../../components/ui";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../../components/workspace";
import { useLoad } from "./common";

type Summary = {
  id: string;
  source: string;
  state: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};
type GrafanaSource = { uid: string; name: string; type: string };
type Plan = {
  folders?: unknown[];
  dashboards?: { uid: string; title: string; folderTitle: string }[];
  datasources?: GrafanaSource[];
  libraryPanels?: unknown[];
  alertRules?: unknown;
  contactPoints?: unknown[];
  policies?: unknown;
  muteTimings?: unknown[];
  errors?: string[];
};
type Report = {
  dashboards?: number;
  contactPoints?: number;
  timeIntervals?: number;
  policies?: boolean;
  alertRules?: string;
  notMigrated?: string[];
};
type Migration = {
  state: string;
  source: string;
  plan: Plan | null;
  report: Report | null;
};
type Source = { uid: string; name: string; kind: string };

const stateTone: Record<string, [Tone, string]> = {
  reading: ["neutral", "Reading Grafana"],
  planned: ["good", "Ready to Apply"],
  applied: ["good", "Applied"],
};

export default function GrafanaMigration({ user }: { user: User }) {
  const list = useLoad(() => api<Summary[]>("/observe/migrations"), [], {
    keys: ["api:/observe/migrations"],
  });
  const [open, setOpen] = useState("");
  const [url, setUrl] = useState("");
  const [token, setToken] = useState("");
  const [allowPrivate, setAllowPrivate] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const start = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    api<{ id: string }>("/observe/migrations/grafana", "POST", {
      url: url.trim(),
      token,
      allowPrivate,
    })
      .then((r) => {
        setToken("");
        setOpen(r.id);
        void list.reload();
      })
      .catch((err) => setError(message(err)))
      .finally(() => setBusy(false));
  };
  if (user.role !== "admin")
    return (
      <div className="workspace-page ox-page">
        <ResourceHeader title="Grafana Migration" />
        <p>Only administrators migrate from Grafana.</p>
      </div>
    );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Grafana Migration" }]}
        title="Grafana Migration"
      />
      <Panel title="Read a Grafana Instance">
        <form onSubmit={start} className="ox-form">
          <ErrorBox error={error} />
          <p className="help-text">
            Use a Grafana service account token with the Viewer role (Admin to
            read alerting). Core reads folders, dashboards, data sources,
            library panels, alert rules, contact points, notification policies
            and mute timings; nothing changes here until you apply.
          </p>
          <Field label="Grafana Address" required>
            <input
              type="url"
              value={url}
              placeholder="https://grafana.example.com"
              onChange={(e) => setUrl(e.target.value)}
            />
          </Field>
          <Field label="Service Account Token" required>
            <input
              type="password"
              autoComplete="off"
              value={token}
              onChange={(e) => setToken(e.target.value)}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={allowPrivate}
              onChange={(e) => setAllowPrivate(e.target.checked)}
            />
            Grafana is on a private network
          </label>
          <div className="button-row">
            <button
              type="submit"
              className="primary"
              disabled={busy || !url.trim() || !token}
            >
              Read Grafana
            </button>
          </div>
        </form>
      </Panel>
      {list.data && list.data.length === 0 && (
        <Empty title="No Migrations">
          Read a Grafana instance to see what it holds before anything is
          brought over.
        </Empty>
      )}
      {list.data && list.data.length > 0 && (
        <Panel title="Migrations" meta={String(list.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Migrations"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Grafana</th>
                  <th scope="col">State</th>
                  <th scope="col">Started</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.data.map((s) => {
                  const [tone, word] = stateTone[s.state] ?? [
                    "neutral",
                    s.state,
                  ];
                  return (
                    <tr key={s.id}>
                      <th scope="row">{s.source}</th>
                      <td>
                        <Status tone={tone}>{word}</Status>
                      </td>
                      <td>
                        <Ago at={s.createdAt} /> by {s.createdBy}
                      </td>
                      <td>
                        <button
                          type="button"
                          aria-pressed={open === s.id}
                          onClick={() => setOpen(open === s.id ? "" : s.id)}
                        >
                          {open === s.id ? "Close" : "Open"}
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {open && (
        <MigrationView
          key={open}
          id={open}
          onChanged={() => void list.reload()}
        />
      )}
    </div>
  );
}

const count = (x: unknown) => (Array.isArray(x) ? x.length : x ? 1 : 0);

function MigrationView({
  id,
  onChanged,
}: {
  id: string;
  onChanged: () => void;
}) {
  const [m, setM] = useState<Migration | null>(null);
  const [error, setError] = useState("");
  const [sources, setSources] = useState<Source[]>([]);
  const [map, setMap] = useState<Record<string, string>>({});
  const [keepColours, setKeepColours] = useState(true);
  const [contacts, setContacts] = useState(true);
  const [policies, setPolicies] = useState(true);
  const [report, setReport] = useState<Report | null>(null);
  const [busy, setBusy] = useState(false);
  const load = () =>
    api<Migration>(`/observe/migrations/${id}`)
      .then((x) => {
        setM(x);
        if (x.state === "applied" && x.report) setReport(x.report);
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    api<Source[]>("/observe/datasources")
      .then(setSources)
      .catch(() => setSources([]));
  }, [id]);
  // Reading Grafana takes a while; the plan arrives with a live update.
  useLive(["api:/observe/migrations/" + id], load, {
    poll: m?.state === "reading" ? 5000 : 60_000,
  });
  const apply = () => {
    setBusy(true);
    setError("");
    api<Report>(`/observe/migrations/${id}/apply`, "POST", {
      datasources: map,
      keepColours,
      contactPoints: contacts,
      policies,
      rules: true,
    })
      .then((r) => {
        setReport(r);
        onChanged();
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  if (!m) return <ErrorBox error={error} />;
  const plan = m.plan;
  return (
    <Panel title={"Migration from " + m.source}>
      <ErrorBox error={error} />
      {m.state === "reading" && (
        <p role="status">Reading Grafana. This page updates when it is done.</p>
      )}
      {plan && (
        <>
          <dl className="ox-facts" aria-label="What Grafana holds">
            <dt>Dashboards</dt>
            <dd>{count(plan.dashboards)}</dd>
            <dt>Folders</dt>
            <dd>{count(plan.folders)}</dd>
            <dt>Data Sources</dt>
            <dd>{count(plan.datasources)}</dd>
            <dt>Library Panels</dt>
            <dd>{count(plan.libraryPanels)}</dd>
            <dt>Contact Points</dt>
            <dd>{count(plan.contactPoints)}</dd>
            <dt>Mute Timings</dt>
            <dd>{count(plan.muteTimings)}</dd>
            <dt>Notification Policies</dt>
            <dd>{plan.policies ? "A policy tree" : "None"}</dd>
          </dl>
          {(plan.errors ?? []).length > 0 && (
            <div className="ox-note" role="note">
              <strong>Not read</strong>
              <ul>
                {plan.errors!.map((e) => (
                  <li key={e}>{e}</li>
                ))}
              </ul>
            </div>
          )}
          {(plan.datasources ?? []).length > 0 && (
            <fieldset>
              <legend>Data Sources</legend>
              <p className="help-text">
                Dashboards that read a Grafana data source read the one you
                choose here instead. Unmapped panels import without a source.
              </p>
              {plan.datasources!.map((d) => (
                <Field key={d.uid} label={`${d.name} (${d.type})`}>
                  <select
                    value={map[d.uid] ?? ""}
                    onChange={(e) =>
                      setMap({ ...map, [d.uid]: e.target.value })
                    }
                  >
                    <option value="">Leave Unmapped</option>
                    {sources.map((s) => (
                      <option key={s.uid} value={s.uid}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
            </fieldset>
          )}
          <fieldset>
            <legend>Bring Over</legend>
            <label className="check">
              <input
                type="checkbox"
                checked={keepColours}
                onChange={(e) => setKeepColours(e.target.checked)}
              />
              Keep panel colours
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={contacts}
                onChange={(e) => setContacts(e.target.checked)}
              />
              Contact points as Alerters
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={policies}
                onChange={(e) => setPolicies(e.target.checked)}
              />
              Notification policies and mute timings
            </label>
          </fieldset>
          <p>
            Applying imports every dashboard again, so applying twice makes
            copies.
          </p>
          <div className="button-row">
            <button
              type="button"
              className="primary"
              disabled={busy || m.state === "reading"}
              onClick={apply}
            >
              Apply Migration
            </button>
          </div>
        </>
      )}
      {report && (
        <div role="status" aria-live="polite" className="ox-result">
          <h3>Result</h3>
          <dl className="ox-facts">
            <dt>Dashboards Imported</dt>
            <dd>{report.dashboards ?? 0}</dd>
            <dt>Alerters Made</dt>
            <dd>{report.contactPoints ?? 0}</dd>
            <dt>Time Intervals Made</dt>
            <dd>{report.timeIntervals ?? 0}</dd>
            <dt>Policy Tree</dt>
            <dd>{report.policies ? "Applied" : "Not applied"}</dd>
          </dl>
          {report.alertRules && <p>Alert rules: {report.alertRules}</p>}
          {(report.notMigrated ?? []).length > 0 && (
            <>
              <h4>Not Migrated</h4>
              <ul>
                {report.notMigrated!.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </Panel>
  );
}
