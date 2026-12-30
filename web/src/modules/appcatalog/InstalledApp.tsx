import { useRef, useState, type FormEvent } from "react";
import { ArrowLeft, ExternalLink, Wrench } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import {
  ReviewDialog,
  ReviewStep,
  useReview,
} from "../../components/ReviewStep";
import { StickyContext } from "../../components/StickyContext";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import type { Review } from "../../lib/review";
import { allAccepted, RiskList, VariableFields } from "./fields";
import { openApp } from "./Installed";
import {
  askedFor,
  busy as working,
  openable,
  status,
  stepStatus,
  type AppDetail,
  type InstallationDetail,
  type Plan,
} from "./types";

type Started = { id: string; jobId: string };

// InstalledApp is one installed app: how it runs, what was set up around it
// and what of that is no longer as it was made.
export default function InstalledApp({
  id,
  notice,
  onStarted,
  onBack,
}: {
  id: string;
  notice: string;
  onStarted: (jobId: string, text: string) => void;
  onBack: () => void;
}) {
  const path = "/app-catalog/installations/" + encodeURIComponent(id);
  const read = useList<InstallationDetail>(path, { isEmpty: () => false });
  const app = read.data;
  const [dialog, setDialog] = useState<"" | "update" | "uninstall">(""),
    [secrets, setSecrets] = useState<Record<string, string> | null>(null),
    [clientSecret, setClientSecret] = useState(""),
    [error, setError] = useState("");
  const head = useRef<HTMLDivElement>(null);
  usePoll(() => void read.retry(), app && working(app) ? 3000 : null);
  async function repair() {
    setError("");
    try {
      const r = await api<Started>(path + "/repair", "POST", {});
      onStarted(r.jobId, `Repairing ${app?.name}.`);
      void read.retry();
    } catch (e) {
      setError(message(e));
    }
  }
  async function reveal() {
    setError("");
    try {
      const r = await api<{
        values: Record<string, string>;
        clientSecret: string;
      }>(path + "/reveal", "POST", {});
      setSecrets(r.values);
      setClientSecret(r.clientSecret);
    } catch (e) {
      setError(message(e));
    }
  }
  const url = app && openable(app.url);
  const [tone, label] = app ? status(app) : (["neutral", ""] as const);
  const wait = app && working(app) ? "An execution is working on it" : "";
  return (
    <section className="workspace-page" aria-labelledby="installed-app-page">
      {app && (
        <StickyContext
          watch={head}
          title={app.name}
          kind={app.appName}
          where={[app.server]}
        />
      )}
      <button type="button" className="text-button app-back" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Installed Apps
      </button>
      <div className="resource-head-row" ref={head}>
        <div className="resource-identity">
          <div className="resource-title">
            <h1 id="installed-app-page">{app ? app.name : "App"}</h1>
            {app && <span className={"status-text " + tone}>{label}</span>}
          </div>
          {app && (
            <p className="resource-meta">
              {app.appName} {app.version} on {app.server}
              {app.url && `, at ${app.url}`}
            </p>
          )}
        </div>
        {app && (
          <ActionGroup
            variant="header"
            target={app.name}
            main={[
              ...(url
                ? [
                    {
                      label: "Open App",
                      icon: ExternalLink,
                      primary: true,
                      onSelect: () => openApp(url),
                    },
                  ]
                : []),
              {
                label: app.latest ? "Update" : "Change Settings",
                disabled: !!wait || app.state !== "active",
                reason: wait || undefined,
                onSelect: () => setDialog("update"),
              },
            ]}
            more={[
              {
                label: "Repair",
                disabled: !!wait,
                reason: wait || undefined,
                onSelect: () => void repair(),
              },
              ...(app.secrets.length > 0 || app.signOn
                ? [{ label: "Show Secrets", onSelect: () => void reveal() }]
                : []),
              {
                label: "Export",
                onSelect: () =>
                  window.location.assign("/api" + path + "/export"),
              },
              {
                label: "Uninstall",
                danger: true,
                disabled: !!wait,
                reason: wait || undefined,
                onSelect: () => setDialog("uninstall"),
              },
            ]}
          />
        )}
      </div>
      {notice && (
        <p className="panel-note" role="status">
          {notice}
        </p>
      )}
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading the app…" empty={null}>
        {app && (
          <>
            {app.message && (
              <p className="inline-note" role="status">
                {app.message}
              </p>
            )}
            {app.latest && (
              <p className="panel-note">
                Version {app.latest} is available.
                {app.nextNotes.some((n) => n.breaking) &&
                  " It has a breaking change: read its notes before you update."}
              </p>
            )}
            {app.drift.length > 0 && (
              <section className="rpanel" aria-labelledby="app-drift-title">
                <header>
                  <h2 id="app-drift-title">Needs Attention</h2>
                  {app.drift.some((d) => d.repairable) && (
                    <button
                      type="button"
                      disabled={!!wait}
                      title={wait || undefined}
                      onClick={() => void repair()}
                    >
                      <Wrench size={16} aria-hidden="true" /> Repair
                    </button>
                  )}
                </header>
                <TableWrap label="What needs attention">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">What</th>
                        <th scope="col">Found</th>
                      </tr>
                    </thead>
                    <tbody>
                      {app.drift.map((d) => (
                        <tr key={d.step}>
                          <th scope="row">{d.label}</th>
                          <td>
                            {d.detail}
                            {!d.repairable && (
                              <span className="row-detail">
                                A repair cannot fix this.
                              </span>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              </section>
            )}
            <section className="rpanel" aria-labelledby="app-steps-title">
              <header>
                <h2 id="app-steps-title">Setup</h2>
              </header>
              <TableWrap label="What was set up">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">What</th>
                      <th scope="col">State</th>
                      <th scope="col">Detail</th>
                    </tr>
                  </thead>
                  <tbody>
                    {app.steps.map((s) => {
                      const [t, l] = stepStatus(s.state);
                      return (
                        <tr key={s.key}>
                          <th scope="row">{s.label}</th>
                          <td>
                            <span className={"status-text " + t}>{l}</span>
                          </td>
                          <td>{s.detail}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </TableWrap>
            </section>
            <section className="rpanel" aria-labelledby="app-settings-title">
              <header>
                <h2 id="app-settings-title">Settings</h2>
              </header>
              <TableWrap label="Settings">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Setting</th>
                      <th scope="col">Value</th>
                    </tr>
                  </thead>
                  <tbody>
                    {app.manifest.variables.map((v) => (
                      <tr key={v.name}>
                        <th scope="row">{v.label}</th>
                        <td className="mono">
                          {v.type !== "secret"
                            ? app.values[v.name] || "Not set"
                            : secrets
                              ? secrets[v.name] || "Not set"
                              : app.secrets.includes(v.name)
                                ? "Hidden"
                                : "Not set"}
                        </td>
                      </tr>
                    ))}
                    {app.signOn &&
                      [
                        ["Sign-On Issuer", app.signOn.issuer],
                        ["Sign-On Configuration", app.signOn.discovery],
                        ["Sign-On Client ID", app.signOn.clientId],
                        [
                          "Sign-On Client Secret",
                          secrets ? clientSecret || "Not set" : "Hidden",
                        ],
                      ].map(([label, value]) => (
                        <tr key={label}>
                          <th scope="row">{label}</th>
                          <td className="mono">{value}</td>
                        </tr>
                      ))}
                    {app.options.database.install && (
                      <tr>
                        <th scope="row">Shared Database</th>
                        <td className="mono">
                          {app.options.database.name} on{" "}
                          {app.options.database.host}
                        </td>
                      </tr>
                    )}
                    <tr>
                      <th scope="row">Images</th>
                      <td className="mono">
                        {app.inspection.images.map((i) => (
                          <span className="row-detail" key={i.service}>
                            {i.service}: {i.image}
                          </span>
                        ))}
                      </td>
                    </tr>
                    <tr>
                      <th scope="row">Installed</th>
                      <td>
                        {formatDateTime(app.createdAt)}
                        {app.createdBy && ` by ${app.createdBy}`}
                      </td>
                    </tr>
                  </tbody>
                </table>
              </TableWrap>
              {app.notes && <p className="panel-note">{app.notes}</p>}
            </section>
          </>
        )}
      </ListState>
      {app && dialog === "update" && (
        <UpdateDialog
          app={app}
          path={path}
          onClose={() => setDialog("")}
          onStarted={(jobId) => {
            setDialog("");
            onStarted(jobId, `Updating ${app.name}.`);
            void read.retry();
          }}
        />
      )}
      {app && dialog === "uninstall" && (
        <UninstallDialog
          app={app}
          path={path}
          onClose={() => setDialog("")}
          onStarted={(jobId) => {
            setDialog("");
            onStarted(jobId, `Uninstalling ${app.name}.`);
            void read.retry();
          }}
        />
      )}
    </section>
  );
}

function UpdateDialog({
  app,
  path,
  onClose,
  onStarted,
}: {
  app: InstallationDetail;
  path: string;
  onClose: () => void;
  onStarted: (jobId: string) => void;
}) {
  // The catalog's app has the new version's settings; without it (its
  // catalog is gone) the installed version's are changed.
  const next = useList<AppDetail>(
    app.latest
      ? `/app-catalog/apps/${encodeURIComponent(app.source)}/${encodeURIComponent(app.app)}`
      : null,
    { isEmpty: () => false },
  );
  const target = app.latest ? next.data : app;
  const policy = app.steps.some(
    (s) => s.key === "backup" && s.state === "done",
  );
  const [values, setValues] = useState<Record<string, string>>({}),
    [accept, setAccept] = useState<string[]>([]),
    [backupFirst, setBackupFirst] = useState(policy),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const review = useReview<
    { values: Record<string, string>; backupFirst: boolean },
    Plan
  >();
  const shown = Object.fromEntries(
    (target?.manifest.variables ?? []).map((v) => [
      v.name,
      values[v.name] ??
        (v.type === "secret" ? "" : (app.values[v.name] ?? v.default)),
    ]),
  );
  async function ask(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setAccept([]);
    try {
      await review.open({ values: shown, backupFirst }, (b) =>
        api<Plan>(path + "/update/review", "POST", b),
      );
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function update() {
    if (!review.step) return;
    setBusy(true);
    setError("");
    try {
      const r = await api<Started>(path + "/update", "POST", {
        ...review.step.body,
        accept,
        reviewed: review.step.review.reviewed,
      });
      onStarted(r.jobId);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        app.latest
          ? `Update ${app.name} to ${app.latest}`
          : `Change ${app.name}`
      }
      onClose={onClose}
      wide
    >
      {review.step && (
        <ReviewStep
          review={review.step.review}
          busyLabel="Starting…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            review.close();
          }}
          ready={allAccepted(review.step.review, accept)}
          onConfirm={() => void update()}
        >
          <RiskList
            risks={review.step.review.risks}
            accepted={accept}
            onChange={setAccept}
          />
        </ReviewStep>
      )}
      <form onSubmit={ask} className="fleet-form" hidden={review.step !== null}>
        <ErrorBox error={error} />
        {app.nextNotes.map((n) => (
          <p key={n.version} className={n.breaking ? "inline-note" : undefined}>
            <strong>
              {n.version}
              {n.breaking && ", breaking change"}
            </strong>
            : {n.text}
          </p>
        ))}
        {target ? (
          <VariableFields
            list={askedFor(
              target.manifest,
              app.signOn ? app.options.sso.provider : "",
              app.options.database.install,
            )}
            values={shown}
            keep
            onChange={setValues}
          />
        ) : (
          <ListState
            read={next}
            loading="Loading the new version…"
            empty={null}
          />
        )}
        {policy && (
          <label className="check">
            <input
              type="checkbox"
              checked={backupFirst}
              onChange={(e) => setBackupFirst(e.target.checked)}
            />
            Back the app up first
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !target}>
            {busy ? "Checking…" : "Review"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function UninstallDialog({
  app,
  path,
  onClose,
  onStarted,
}: {
  app: InstallationDetail;
  path: string;
  onClose: () => void;
  onStarted: (jobId: string) => void;
}) {
  const made = (key: string) =>
    app.steps.some((s) => s.key === key && s.state === "done");
  const [volumes, setVolumes] = useState(false),
    [monitor, setMonitor] = useState(made("monitor")),
    [backup, setBackup] = useState(false),
    [confirm, setConfirm] = useState(""),
    [reviewing, setReviewing] = useState(false);
  const body = { volumes, monitor, backup, confirm };
  if (reviewing)
    return (
      <ReviewDialog
        title={"Uninstall " + app.name}
        danger
        busyLabel="Starting…"
        load={() => api<Review>(path + "/uninstall/review", "POST", body)}
        onClose={() => setReviewing(false)}
        onConfirm={async () => {
          const r = await api<Started>(path + "/uninstall", "POST", body);
          onStarted(r.jobId);
        }}
      />
    );
  return (
    <Modal title={"Uninstall " + app.name} onClose={onClose}>
      <form
        className="fleet-form"
        onSubmit={(e) => {
          e.preventDefault();
          setReviewing(true);
        }}
      >
        <p>
          Its containers and route are removed. Choose what else goes with them.
        </p>
        {made("monitor") && (
          <label className="check">
            <input
              type="checkbox"
              checked={monitor}
              onChange={(e) => setMonitor(e.target.checked)}
            />
            Remove its monitor
          </label>
        )}
        {made("backup") && (
          <label className="check">
            <input
              type="checkbox"
              checked={backup}
              onChange={(e) => setBackup(e.target.checked)}
            />
            Remove its backup policy (snapshots stay in the repository)
          </label>
        )}
        {app.inspection.volumes.length > 0 && (
          <label className="check">
            <input
              type="checkbox"
              checked={volumes}
              onChange={(e) => setVolumes(e.target.checked)}
            />
            Delete its data ({app.inspection.volumes.length}{" "}
            {app.inspection.volumes.length === 1 ? "volume" : "volumes"})
          </label>
        )}
        {volumes && (
          <Field
            label={`Type ${app.name} to delete its data`}
            hint="This cannot be undone."
            keepHint
          >
            <input
              required
              autoComplete="off"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Review</button>
        </div>
      </form>
    </Modal>
  );
}
