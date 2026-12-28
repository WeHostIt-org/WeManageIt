import { useCallback, useEffect, useMemo, useState } from "react";
import { Archive, Bell, FileCog, KeyRound, Package } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { tabKeys, Ago, Panel, Status } from "../../components/workspace";
import { DiffView } from "../delivery/Versions";
import "./crowdsec.css";
import type { CrowdSecRequest } from "./model";
import {
  changeText,
  externalText,
  filterCatalog,
  hubActions,
  hubState,
  isNotification,
  kindText,
  notificationName,
  reasonText,
  sharedName,
  sizeText,
  templateValid,
  type Backup,
  type ConfigView,
  type HubOp,
  type Plan,
  type Registration,
  type Template,
} from "./hub";

const kinds = [
  "collections",
  "parsers",
  "scenarios",
  "postoverflows",
  "contexts",
  "appsec-configs",
  "appsec-rules",
];

const actionText = { install: "Install", upgrade: "Upgrade", remove: "Remove" };

/** CrowdSecManage is a Server's hub and configuration management: every
 * change is a plan reviewed here, applied after a recent sign-in. */
export function CrowdSecManage({
  environment,
  serverName,
  lapi,
  onRequest,
}: {
  environment: string;
  serverName: string;
  lapi: boolean;
  onRequest: (r: CrowdSecRequest) => void;
}) {
  const [view, setView] = useState<
    "hub" | "config" | "backups" | "registrations"
  >("hub");
  const [data, setData] = useState<ConfigView | null>(null),
    [error, setError] = useState(""),
    [plan, setPlan] = useState<Plan | null>(null),
    [loading, setLoading] = useState(false);
  const load = useCallback(async () => {
    setLoading(true);
    try {
      setData(
        await api<ConfigView>(`/environments/${environment}/crowdsec/config`),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }, [environment]);
  useEffect(() => {
    void load();
  }, [load]);
  async function makePlan(body: object) {
    setError("");
    try {
      setPlan(
        await api<Plan>(
          `/environments/${environment}/crowdsec/plans`,
          "POST",
          body,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="crowdsec-manage">
      <ErrorBox error={error} />
      {data?.config.recovered && (
        <p className="inline-error" role="status">
          {data.config.recovered}
        </p>
      )}
      {data?.config.applying && (
        <p className="panel-note" role="status">
          A change is still running on this Server. New plans wait until it
          finishes.
        </p>
      )}
      <div
        className="host-tabs"
        role="tablist"
        aria-label="Hub and configuration"
      >
        {(
          [
            ["hub", "Hub"],
            ["config", "Configuration"],
            ["backups", "Backups"],
            ["registrations", "Registrations"],
          ] as const
        ).map(([v, label]) => (
          <button
            key={v}
            type="button"
            role="tab"
            aria-selected={view === v}
            tabIndex={view === v ? 0 : -1}
            onKeyDown={tabKeys}
            className={view === v ? "active" : ""}
            onClick={() => setView(v)}
          >
            {label}
          </button>
        ))}
      </div>
      {(view === "hub" || view === "config") &&
        (!data ? (
          !error && <LoadingPlaceholder label="Reading CrowdSec…" inset />
        ) : view === "hub" ? (
          <HubView
            environment={environment}
            data={data}
            reload={load}
            loading={loading}
            onPlan={(ops, hubUpdate) =>
              void makePlan({ kind: "hub", hub: ops, hubUpdate })
            }
          />
        ) : (
          <ConfigPanel
            data={data}
            onTemplate={(t) => void makePlan({ kind: "template", template: t })}
          />
        ))}
      {view === "backups" && (
        <BackupsView
          environment={environment}
          onRestore={(id, database) =>
            void makePlan({ kind: "restore", backupId: id, database })
          }
        />
      )}
      {view === "registrations" && (
        <RegistrationsView environment={environment} lapi={lapi} />
      )}
      {plan && (
        <PlanDialog
          plan={plan}
          serverName={serverName}
          onClose={() => setPlan(null)}
          onReplan={(body) => void makePlan(body)}
          onDone={(r) => {
            setPlan(null);
            onRequest(r);
            void load();
          }}
        />
      )}
    </div>
  );
}

/** HubView browses the hub catalog and gathers actions into one plan. */
function HubView({
  environment,
  data,
  reload,
  loading,
  onPlan,
}: {
  environment: string;
  data: ConfigView;
  reload: () => Promise<void>;
  loading: boolean;
  onPlan: (ops: HubOp[], hubUpdate: boolean) => void;
}) {
  const [kind, setKind] = useState(""),
    [show, setShow] = useState<"all" | "installed" | "updates">("installed"),
    [q, setQ] = useState(""),
    [ops, setOps] = useState<HubOp[]>([]),
    [hubUpdate, setHubUpdate] = useState(false),
    [error, setError] = useState("");
  const held = useMemo(
    () => new Map(data.holds.map((h) => [h.kind + ":" + h.name, h])),
    [data.holds],
  );
  const list = useMemo(
    () => filterCatalog(data.config.catalog, kind, show, q),
    [data.config.catalog, kind, show, q],
  );
  const shown = list.slice(0, 200);
  const planned = (k: string, n: string) =>
    ops.find((o) => o.kind === k && o.name === n);
  function toggle(op: HubOp) {
    setOps((cur) =>
      planned(op.kind, op.name)?.action === op.action
        ? cur.filter((o) => !(o.kind === op.kind && o.name === op.name))
        : [
            ...cur.filter((o) => !(o.kind === op.kind && o.name === op.name)),
            op,
          ],
    );
  }
  async function hold(k: string, n: string, on: boolean) {
    setError("");
    try {
      await api(`/environments/${environment}/crowdsec/hub/holds`, "PUT", {
        kind: k,
        name: n,
        hold: on,
        reason: on ? "Held from the CrowdSec tab" : "",
      });
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Hub"
      meta={`${data.config.catalog.filter((x) => x.installed).length} installed`}
      flush
    >
      <ErrorBox error={error} />
      <div className="cs-toolbar">
        <select
          aria-label="Kind"
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          <option value="">All Kinds</option>
          {kinds.map((k) => (
            <option key={k} value={k}>
              {kindText(k)}
            </option>
          ))}
        </select>
        <select
          aria-label="Show"
          value={show}
          onChange={(e) => setShow(e.target.value as typeof show)}
        >
          <option value="installed">Installed</option>
          <option value="updates">Updates Available</option>
          <option value="all">Whole Catalog</option>
        </select>
        <input
          aria-label="Search the hub"
          placeholder="Search names and descriptions"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <button type="button" onClick={() => void reload()} disabled={loading}>
          {loading ? "Reading…" : "Read Again"}
        </button>
      </div>
      {shown.length === 0 ? (
        <p className="panel-note">No hub item matches.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="Hub catalog">
            <thead>
              <tr>
                <th>Item</th>
                <th>Kind</th>
                <th>State</th>
                <th>Version</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((x) => {
                const key = x.kind + ":" + x.name,
                  isHeld = held.has(key),
                  mine = planned(x.kind, x.name);
                return (
                  <tr key={key}>
                    <td>
                      <code>{x.name}</code>
                      {x.description && (
                        <div className="muted">{x.description}</div>
                      )}
                    </td>
                    <td>{kindText(x.kind)}</td>
                    <td>
                      {hubState(x, isHeld)}
                      {isHeld && (
                        <div className="muted">
                          Held until{" "}
                          {formatDate(held.get(key)?.expiresAt ?? "")}
                        </div>
                      )}
                    </td>
                    <td>
                      {x.installed && x.localVersion
                        ? x.localVersion +
                          (x.upToDate ? "" : ` → ${x.latestVersion}`)
                        : x.latestVersion || (x.local ? "Local" : "Unknown")}
                    </td>
                    <td className="row-actions">
                      {hubActions(x, isHeld).map((a) => (
                        <button
                          key={a}
                          type="button"
                          className={
                            mine?.action === a
                              ? a === "remove"
                                ? "danger"
                                : "primary"
                              : ""
                          }
                          aria-pressed={mine?.action === a}
                          onClick={() =>
                            toggle({ action: a, kind: x.kind, name: x.name })
                          }
                        >
                          {actionText[a]}
                        </button>
                      ))}
                      {x.installed && !x.local && (
                        <button
                          type="button"
                          onClick={() => void hold(x.kind, x.name, !isHeld)}
                        >
                          {isHeld ? "Let Go" : "Hold"}
                        </button>
                      )}
                      {isHeld && (
                        <button
                          type="button"
                          onClick={() => void hold(x.kind, x.name, true)}
                        >
                          Renew Hold
                        </button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {list.length > shown.length && (
        <p className="panel-note">
          Showing {shown.length} of {list.length}. Search to narrow the list.
        </p>
      )}
      <div className="cs-toolbar">
        <label className="check">
          <input
            type="checkbox"
            checked={hubUpdate}
            onChange={(e) => setHubUpdate(e.target.checked)}
          />{" "}
          Refresh the Hub Index First
        </label>
        <button
          type="button"
          className="primary"
          disabled={ops.length === 0}
          onClick={() => onPlan(ops, hubUpdate)}
        >
          <Package size={16} aria-hidden="true" /> Review Plan
          {ops.length ? ` (${ops.length})` : ""}
        </button>
        {ops.length > 0 && (
          <button type="button" onClick={() => setOps([])}>
            Clear
          </button>
        )}
      </div>
      <p className="help-text panel-note">
        Choose Install, Upgrade or Remove on items, then review the plan. A held
        item is left out of upgrades made from WeManageIt until its hold ends,
        and so is a collection that includes it. Renew a hold to keep it.
      </p>
    </Panel>
  );
}

/** ConfigPanel shows health findings, connectivity, AppSec, bouncers and
 * the masked configuration, with acquisition templates. */
function ConfigPanel({
  data,
  onTemplate,
}: {
  data: ConfigView;
  onTemplate: (t: Template) => void;
}) {
  const c = data.config;
  const [adding, setAdding] = useState<"" | "source" | "notification">("");
  const tone = (s: string) =>
    s === "ok" ? "good" : s === "failed" ? "bad" : "unknown";
  return (
    <>
      {data.findings.length > 0 && (
        <Panel title="Findings">
          <ul className="cs-list">
            {data.findings.map((f) => (
              <li key={f.text}>
                <Status
                  tone={
                    f.level === "info"
                      ? "neutral"
                      : f.level === "warning"
                        ? "warn"
                        : "bad"
                  }
                >
                  {f.text}
                </Status>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <Panel title="Connectivity" meta={<Ago at={c.health.at} />}>
        <dl className="cs-facts">
          <dt>CrowdSec</dt>
          <dd>
            <Status tone={c.health.running ? "good" : "bad"}>
              {c.health.running ? "Running" : "Not answering"}
            </Status>
          </dd>
          <dt>Local API</dt>
          <dd>
            <Status tone={tone(c.health.lapi)}>
              {c.health.lapi === "ok"
                ? "Reachable"
                : c.health.lapi === "failed"
                  ? "Unreachable"
                  : "Not here"}
            </Status>
          </dd>
          <dt>Online API</dt>
          <dd>
            <Status tone={tone(c.health.capi)}>
              {c.health.capi === "ok"
                ? "Reachable"
                : c.health.capi === "failed"
                  ? "Unreachable"
                  : "Not configured"}
            </Status>
          </dd>
          <dt>AppSec</dt>
          <dd>
            {c.appsec.listening.length
              ? `Listening on ${c.appsec.listening.join(", ")} · ${c.appsec.rules} rules`
              : "Not running"}
          </dd>
        </dl>
      </Panel>
      {c.remediation.bouncers.length > 0 && (
        <Panel title="Remediation" flush>
          <div className="table-scroll">
            <table aria-label="What bouncers can enforce">
              <thead>
                <tr>
                  <th>Bouncer</th>
                  <th>Type</th>
                  <th>Captcha</th>
                  <th>Last Pull</th>
                </tr>
              </thead>
              <tbody>
                {c.remediation.bouncers.map((b) => {
                  const pull = c.health.bouncers.find(
                    (h) => h.name === b.name,
                  )?.lastPull;
                  return (
                    <tr key={b.name}>
                      <td>{b.name}</td>
                      <td>{b.type || "Unknown"}</td>
                      <td>
                        {b.captcha === "yes"
                          ? "Supported"
                          : b.captcha === "no"
                            ? "Not supported"
                            : "Unknown"}
                      </td>
                      <td>{pull ? <Ago at={pull} /> : "Never"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      <Panel
        title="Configuration Files"
        meta="Secrets masked"
        action={
          <div className="row-actions">
            <button type="button" onClick={() => setAdding("source")}>
              <FileCog size={16} aria-hidden="true" /> Add Log Source
            </button>
            <button type="button" onClick={() => setAdding("notification")}>
              <Bell size={16} aria-hidden="true" /> Add Notification
            </button>
          </div>
        }
      >
        <p className="muted">
          Shown read-only. WeManageIt writes only its own log sources and
          notifications (files named wmi-…) through templates.
        </p>
        {c.files.length === 0 ? (
          <p className="panel-note">No configuration files were read.</p>
        ) : (
          c.files.map((f) => (
            <details key={f.path} className="cs-file">
              <summary>
                <code>{f.path}</code> <span className="muted">{f.class}</span>
                {f.own && <span className="muted"> · WeManageIt</span>}
                {!!f.masked && (
                  <span className="muted"> · {f.masked} masked</span>
                )}
              </summary>
              {f.error ? (
                <p className="inline-error">{f.error}</p>
              ) : (
                <pre className="cs-code">{f.content}</pre>
              )}
              {f.own && notificationName(f.path) && (
                <button
                  type="button"
                  className="danger"
                  onClick={() =>
                    onTemplate({
                      kind: "notification-remove",
                      name: notificationName(f.path),
                    })
                  }
                >
                  Remove Notification
                </button>
              )}
              {f.own && !notificationName(f.path) && (
                <button
                  type="button"
                  className="danger"
                  onClick={() =>
                    onTemplate({
                      kind: "acquisition-remove",
                      name: f.path
                        .replace(/^acquis\.d\/wmi-/, "")
                        .replace(/\.yaml$/, ""),
                    })
                  }
                >
                  Remove Log Source
                </button>
              )}
            </details>
          ))
        )}
      </Panel>
      {adding && (
        <TemplateDialog
          notification={adding === "notification"}
          onClose={() => setAdding("")}
          onSubmit={(t) => {
            setAdding("");
            onTemplate(t);
          }}
        />
      )}
    </>
  );
}

/** NotificationFields fills in a notification template: the webhook and
 * header come from secret Shared Values, named here and read only when the
 * plan runs. */
function NotificationFields({
  kind,
  secretValue,
  headerValue,
  onSecret,
  onHeader,
}: {
  kind: Template["kind"];
  secretValue: string;
  headerValue: string;
  onSecret: (v: string) => void;
  onHeader: (v: string) => void;
}) {
  return (
    <>
      <Field
        label="Webhook Shared Value"
        hint="The name of a secret Shared Value holding the https webhook address."
      >
        <input value={secretValue} onChange={(e) => onSecret(e.target.value)} />
      </Field>
      {kind === "notification-http" && (
        <Field
          label="Authorization Shared Value"
          hint="Optional: a secret Shared Value holding the Authorization header."
        >
          <input
            value={headerValue}
            onChange={(e) => onHeader(e.target.value)}
          />
        </Field>
      )}
    </>
  );
}

/** TemplateDialog fills in an acquisition or notification template. */
function TemplateDialog({
  notification,
  onClose,
  onSubmit,
}: {
  notification: boolean;
  onClose: () => void;
  onSubmit: (t: Template) => void;
}) {
  const [kind, setKind] = useState<Template["kind"]>(
      notification ? "notification-http" : "acquisition-file",
    ),
    [name, setName] = useState(""),
    [type, setType] = useState("syslog"),
    [values, setValues] = useState(""),
    [secretValue, setSecretValue] = useState(""),
    [headerValue, setHeaderValue] = useState("");
  if (isNotification(kind)) {
    const n: Template = {
      kind,
      name: name.trim(),
      secretValue: secretValue.trim(),
      ...(kind === "notification-http" && headerValue.trim()
        ? { headerValue: headerValue.trim() }
        : {}),
    };
    return (
      <Modal title="Add Notification" onClose={onClose}>
        <div className="form-grid">
          <Field label="Sends To">
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value as Template["kind"])}
            >
              <option value="notification-http">HTTP Webhook</option>
              <option value="notification-slack">Slack Webhook</option>
            </select>
          </Field>
          <Field
            label="Name"
            hint="Lower-case letters, digits and dashes. The file is notifications/wmi-<name>.yaml."
          >
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <NotificationFields
            kind={kind}
            secretValue={secretValue}
            headerValue={headerValue}
            onSecret={setSecretValue}
            onHeader={setHeaderValue}
          />
        </div>
        <p className="muted">
          CrowdSec sends alerts through it once a profile in profiles.yaml names
          wmi-{name.trim() || "<name>"} under notifications.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="button"
            className="primary"
            disabled={!templateValid(n)}
            onClick={() => onSubmit(n)}
          >
            Review Plan
          </button>
        </div>
      </Modal>
    );
  }
  const list = values
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
  const t: Template = {
    kind,
    name: name.trim(),
    type: type.trim(),
    ...(kind === "acquisition-file" ? { paths: list } : {}),
    ...(kind === "acquisition-journald" ? { unit: values.trim() } : {}),
    ...(kind === "acquisition-docker" ? { containers: list } : {}),
  };
  return (
    <Modal title="Add Log Source" onClose={onClose}>
      <div className="form-grid">
        <Field label="Source">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as Template["kind"])}
          >
            <option value="acquisition-file">Log Files</option>
            <option value="acquisition-journald">Systemd Journal</option>
            <option value="acquisition-docker">Container Logs</option>
          </select>
        </Field>
        <Field
          label="Name"
          hint="Lower-case letters, digits and dashes. The file is acquis.d/wmi-<name>.yaml."
        >
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field
          label="Log Type"
          hint="The label parsers pick logs by, such as syslog or nginx."
        >
          <input value={type} onChange={(e) => setType(e.target.value)} />
        </Field>
        <Field
          label={
            kind === "acquisition-file"
              ? "Log Files"
              : kind === "acquisition-journald"
                ? "Unit"
                : "Containers"
          }
          hint={
            kind === "acquisition-file"
              ? "Paths below /var/log, one per line; * matches."
              : kind === "acquisition-journald"
                ? "Such as ssh.service."
                : "Container names, one per line."
          }
        >
          {kind === "acquisition-journald" ? (
            <input value={values} onChange={(e) => setValues(e.target.value)} />
          ) : (
            <textarea
              rows={3}
              value={values}
              onChange={(e) => setValues(e.target.value)}
            />
          )}
        </Field>
      </div>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!templateValid(t)}
          onClick={() => onSubmit(t)}
        >
          Review Plan
        </button>
      </div>
    </Modal>
  );
}

/** BackupsView lists sealed backups, backs up now and plans restores. */
function BackupsView({
  environment,
  onRestore,
}: {
  environment: string;
  onRestore: (id: string, database: boolean) => void;
}) {
  const [list, setList] = useState<Backup[] | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [restore, setRestore] = useState<Backup | null>(null),
    [withDB, setWithDB] = useState(false);
  const load = useCallback(async () => {
    try {
      setList(
        await api<Backup[]>(`/environments/${environment}/crowdsec/backups`),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [environment]);
  useEffect(() => {
    void load();
  }, [load]);
  async function backup() {
    setBusy(true);
    setError("");
    try {
      await api(`/environments/${environment}/crowdsec/backups`, "POST", {});
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Backups"
      meta="Sealed in WeManageIt"
      flush
      action={
        <button type="button" onClick={() => void backup()} disabled={busy}>
          <Archive size={16} aria-hidden="true" />{" "}
          {busy ? "Backing Up…" : "Back Up Now"}
        </button>
      }
    >
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading backups…" inset />
      ) : list.length === 0 ? (
        <p className="panel-note">No backups yet.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="CrowdSec backups">
            <thead>
              <tr>
                <th>When</th>
                <th>Why</th>
                <th>Holds</th>
                <th>Size</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((b) => (
                <tr key={b.id}>
                  <td>
                    <Ago at={b.createdAt} />
                    <div className="muted">{b.createdBy}</div>
                  </td>
                  <td>
                    {reasonText(b.reason)}
                    {b.note && <div className="muted">{b.note}</div>}
                  </td>
                  <td>
                    {b.files} files
                    {b.includes.database ? " · Local API database" : ""}
                    {b.includes.lists?.length ? " · lists" : ""}
                    {b.includes.databaseNote && (
                      <div className="muted">{b.includes.databaseNote}</div>
                    )}
                    {b.external && (
                      <div className="muted">
                        {externalText(b)}
                        {b.externalError ? `: ${b.externalError}` : ""}
                      </div>
                    )}
                  </td>
                  <td>{sizeText(b.size)}</td>
                  <td className="row-actions">
                    <button
                      type="button"
                      onClick={() => {
                        setWithDB(false);
                        setRestore(b);
                      }}
                    >
                      Restore
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {restore && (
        <Modal title="Restore Backup" onClose={() => setRestore(null)}>
          <p>
            WeManageIt compares the backup with CrowdSec now and shows a plan
            before anything changes. Credentials are named, never shown.
          </p>
          {restore.includes.database && (
            <label className="check">
              <input
                type="checkbox"
                checked={withDB}
                onChange={(e) => setWithDB(e.target.checked)}
              />{" "}
              Also Restore the Local API Database
            </label>
          )}
          {withDB && (
            <p className="inline-error" role="alert">
              CrowdSec stops while its database is replaced. Decisions and
              registrations made since the backup are lost.
            </p>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setRestore(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => {
                onRestore(restore.id, withDB);
                setRestore(null);
              }}
            >
              Review Plan
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

/** RegistrationsView lists bouncers and machines the Local API had, and
 * registers missing ones again, showing their credentials once. */
function RegistrationsView({
  environment,
  lapi,
}: {
  environment: string;
  lapi: boolean;
}) {
  const [list, setList] = useState<Registration[] | null>(null),
    [error, setError] = useState(""),
    [secret, setSecret] = useState<{
      name: string;
      value: string;
      kind: string;
    } | null>(null),
    [busy, setBusy] = useState(""),
    [pending, setPending] = useState<Registration | null>(null),
    [shared, setShared] = useState(""),
    [replace, setReplace] = useState(false),
    [stored, setStored] = useState("");
  const load = useCallback(async () => {
    try {
      setList(
        await api<Registration[]>(
          `/environments/${environment}/crowdsec/registrations`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [environment]);
  useEffect(() => {
    void load();
  }, [load]);
  async function register(r: Registration) {
    setBusy(r.kind + r.name);
    setError("");
    setPending(null);
    const handoff = shared.trim()
      ? { sharedValue: shared.trim(), replaceSharedValue: replace }
      : {};
    try {
      type Answer = {
        name: string;
        credentials?: string;
        key?: string;
        stored: boolean;
        note?: string;
      };
      const a = await api<Answer>(
        `/environments/${environment}/crowdsec/${r.kind === "machine" ? "machines" : "bouncers"}`,
        "POST",
        { name: r.name, ...handoff },
      );
      const value = a.credentials ?? a.key ?? "";
      if (a.stored) setStored(a.note ?? "");
      else {
        setSecret({ name: a.name, value, kind: r.kind });
        if (a.note) setError(a.note);
      }
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  if (!lapi)
    return (
      <Panel title="Registrations">
        <p className="panel-note">The Local API does not run on this Server.</p>
      </Panel>
    );
  return (
    <Panel title="Registrations" meta="Seen in the last 90 days" flush>
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading registrations…" inset />
      ) : list.length === 0 ? (
        <p className="panel-note">No bouncers or machines seen yet.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="Bouncer and machine registrations">
            <thead>
              <tr>
                <th>Name</th>
                <th>Kind</th>
                <th>State</th>
                <th>Last Seen</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((r) => (
                <tr key={r.kind + r.name}>
                  <td>{r.name}</td>
                  <td>{r.kind === "machine" ? "Machine" : "Bouncer"}</td>
                  <td>
                    <Status tone={r.present ? "good" : "warn"}>
                      {r.present ? "Registered" : "Missing"}
                    </Status>
                  </td>
                  <td>
                    <Ago at={r.lastSeen} />
                  </td>
                  <td className="row-actions">
                    {!r.present && (
                      <button
                        type="button"
                        disabled={!!busy}
                        onClick={() => {
                          setShared("");
                          setReplace(false);
                          setPending(r);
                        }}
                      >
                        <KeyRound size={16} aria-hidden="true" /> Register Again
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="help-text panel-note">
        After a Local API loses its database, register what is missing again and
        give each its new credentials: shown once, or saved straight into a
        secret Shared Value that a stack or deployment binds.
      </p>
      {pending && (
        <Modal
          title={
            pending.kind === "machine"
              ? "Register Machine Again"
              : "Register Bouncer Again"
          }
          onClose={() => setPending(null)}
        >
          <div className="form-grid">
            <Field
              label="Save to Shared Value"
              hint="Optional. Leave empty to see the credentials once instead."
            >
              <input
                value={shared}
                placeholder="CROWDSEC_BOUNCER_KEY"
                onChange={(e) => setShared(e.target.value)}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={replace}
                disabled={!shared.trim()}
                onChange={(e) => setReplace(e.target.checked)}
              />
              Replace It If It Exists
            </label>
          </div>
          <p className="muted">
            After saving, redeploy what binds the Shared Value, then check its
            Last Seen here.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPending(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                !!busy || (!!shared.trim() && !sharedName.test(shared.trim()))
              }
              onClick={() => void register(pending)}
            >
              Register
            </button>
          </div>
        </Modal>
      )}
      {stored && (
        <Modal title="Saved to Shared Value" onClose={() => setStored("")}>
          <p>{stored}</p>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => setStored("")}
            >
              Done
            </button>
          </div>
        </Modal>
      )}
      {secret && (
        <Modal
          closeOnBackdrop={false}
          title={
            secret.kind === "machine"
              ? "Machine Credentials"
              : "Bouncer API Key"
          }
          onClose={() => setSecret(null)}
        >
          <p>
            Copy this now: WeManageIt keeps no copy and cannot show it again.
          </p>
          <Field label={secret.name}>
            <textarea
              readOnly
              rows={secret.kind === "machine" ? 4 : 2}
              value={secret.value}
              onFocus={(e) => e.target.select()}
            />
          </Field>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => setSecret(null)}
            >
              Done
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

/** PlanDialog shows a plan and applies it, confirmed by the Server's name
 * and a recent sign-in. */
function PlanDialog({
  plan,
  serverName,
  onClose,
  onReplan,
  onDone,
}: {
  plan: Plan;
  serverName: string;
  onClose: () => void;
  onReplan: (body: object) => void;
  onDone: (r: CrowdSecRequest) => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [force, setForce] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function apply() {
    setBusy(true);
    setError("");
    try {
      onDone(
        await api<CrowdSecRequest>(
          `/environments/${plan.serverId}/crowdsec/plans/${plan.id}/apply`,
          "POST",
          { hash: plan.hash, confirm: confirm.trim(), forceTainted: force },
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // Closing without applying cancels the plan, so it is not left open.
  function cancel() {
    void api(
      `/environments/${plan.serverId}/crowdsec/plans/${plan.id}/cancel`,
      "POST",
    ).catch(() => undefined);
    onClose();
  }
  return (
    <Modal title="Review Plan" onClose={cancel}>
      <ErrorBox error={error} />
      <div className="cs-plan">
        <h3>{plan.label}</h3>
        {plan.warnings.map((w) => (
          <p key={w} className="inline-error" role="alert">
            {w}
          </p>
        ))}
        {plan.effects.length > 0 && (
          <ul className="cs-list">
            {plan.effects.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
        )}
        {plan.databaseTarget && !plan.allowSuperuser && (
          <button
            type="button"
            onClick={() => {
              cancel();
              onReplan({
                kind: "restore",
                backupId: plan.backupId,
                database: true,
                removeReturning: plan.removeReturning,
                allowSuperuser: true,
              });
            }}
          >
            Restore Even If the Database Role Is a Superuser
          </button>
        )}
        {plan.returning.length > 0 && (
          <div>
            <p>
              {plan.removeReturning
                ? "Removed again right after the restore:"
                : "These come back with their old keys:"}
            </p>
            <ul className="cs-list">
              {plan.returning.map((r) => (
                <li key={r}>
                  <code>{r}</code>
                </li>
              ))}
            </ul>
            {!plan.removeReturning && plan.kind === "restore" && (
              <button
                type="button"
                onClick={() => {
                  cancel();
                  onReplan({
                    kind: "restore",
                    backupId: plan.backupId,
                    database: true,
                    removeReturning: true,
                  });
                }}
              >
                Remove Them Again
              </button>
            )}
          </div>
        )}
        {plan.items.length > 0 && (
          <div className="table-scroll">
            <table aria-label="Hub items in the plan">
              <thead>
                <tr>
                  <th>Action</th>
                  <th>Item</th>
                  <th>Note</th>
                </tr>
              </thead>
              <tbody>
                {plan.items.map((i) => (
                  <tr key={i.action + i.kind + i.name}>
                    <td>
                      {actionText[i.action as HubOp["action"]] ?? i.action}
                    </td>
                    <td>
                      <code>{i.name}</code>
                      <div className="muted">
                        {kindText(i.kind)}
                        {i.version ? ` · ${i.version}` : ""}
                      </div>
                    </td>
                    <td>{i.note || (i.dependency ? "Dependency" : "")}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {plan.files.map((f) => (
          <details
            key={f.path}
            open={!!f.diff?.length && plan.files.length < 4}
          >
            <summary>
              <code>{f.path}</code> · {changeText(f.change)}
              {f.sensitive && " · contents not shown"}
            </summary>
            {f.diff && (
              <DiffView
                label={`Changes to ${f.path}`}
                text={f.diff
                  .map((l) => `${l.op === " " ? " " : l.op} ${l.text}`)
                  .join("\n")}
              />
            )}
          </details>
        ))}
        <p className="help-text">
          CrowdSec tests its configuration before it is{" "}
          {plan.reload === "restart" ? "restarted" : "reloaded"}; when the test
          or the health check after fails, everything is put back. A backup is
          taken first.
        </p>
        {plan.approval && (
          <p>Another administrator approves the plan before it runs.</p>
        )}
        {plan.tainted.length > 0 && (
          <label className="check">
            <input
              type="checkbox"
              checked={force}
              onChange={(e) => setForce(e.target.checked)}
            />{" "}
            Overwrite Local Changes to {plan.tainted.join(", ")}
          </label>
        )}
        <Field label={`Type ${serverName} to confirm`}>
          <input value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </Field>
        <p className="muted">
          This plan expires <Ago at={plan.expiresAt} />.
        </p>
        <div className="form-actions">
          <button type="button" onClick={cancel}>
            Cancel
          </button>
          <button
            type="button"
            className="primary"
            disabled={
              busy ||
              confirm.trim() !== serverName ||
              (plan.tainted.length > 0 && !force)
            }
            onClick={() => void apply()}
          >
            {busy ? "Applying…" : "Apply Plan"}
          </button>
        </div>
      </div>
    </Modal>
  );
}
