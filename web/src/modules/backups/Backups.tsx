import { useEffect, useState, type FormEvent } from "react";
import { DatabaseBackup, Download, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import Policies from "./Policies";
import Repositories from "./Repositories";
import Snapshots from "./Snapshots";
import Overview from "./Overview";
import Coverage from "./Coverage";
import RecoveryPage from "./recovery/RecoveryPage";
import ActionGroup from "../../components/ActionGroup";
import { ResourceHeader, Tabs } from "../../components/workspace";
import { targetTitle } from "../../lib/target";
import { size } from "./format";
import { LegacyNotice } from "./layout/LegacyNotice";
import { NotIncluded } from "../../components/Edition";
import { serves, useEdition } from "../../lib/edition";
import "./backups.css";
import { formatDate, formatDateTime, formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

type Snapshot = {
  name: string;
  size: number;
  created: string;
  version: string;
  tables: number;
  rows: number;
  trigger: string;
  actor: string;
};
type Schedule = {
  id: string;
  name: string;
  expression: string;
  timezone: string;
  enabled: boolean;
  nextRun: string;
};
type Overview = {
  settings: { retention: number; version: number };
  directory: string;
  snapshots: Snapshot[];
  schedules: Schedule[];
};

const triggers: Record<string, string> = {
  manual: "Back up now",
  procedure: "Procedure",
  cli: "CLI",
};

// The sections follow how an operator works through backups: is everything
// protected (Overview), what runs (Policies), what can be restored
// (Snapshots), what comes back whole (Recovery: containers and machines),
// where it is kept (Repositories), what is left out (Coverage), and Core's
// own database last.
type Tab =
  | "overview"
  | "policies"
  | "snapshots"
  | "repositories"
  | "coverage"
  | "recovery"
  | "core";
const tabs: [Tab, string][] = [
  ["overview", "Overview"],
  ["policies", "Policies"],
  ["snapshots", "Snapshots"],
  ["recovery", "Recovery"],
  ["repositories", "Repositories"],
  ["coverage", "Coverage"],
  ["core", "Core Database"],
];

/** linkedTab reads #Backups?tab=policies&server=<environment ID>, which the
 * setup checklists open. */
export function linkedTab(hash = location.hash): { tab?: Tab; server: string } {
  const [page, query = ""] = hash.slice(1).split("?");
  if (decodeURIComponent(page) !== "Backups") return { server: "" };
  const q = new URLSearchParams(query);
  return {
    tab: tabs.find(([id]) => id === q.get("tab"))?.[0],
    server: q.get("server") ?? "",
  };
}

// Backups has the servers' backup policies, the repositories they save to,
// and the snapshots of Core's own database.
export default function Backups({
  environments,
  server,
  onClearServer,
  tab: initial,
}: {
  environments: Environment[];
  // server shows one server's recovery points, from its pages.
  server?: string;
  onClearServer?: () => void;
  // tab opens a tab first, such as policies from WeRecoverIt's Server page.
  tab?: "policies" | "repositories";
}) {
  // A standalone app without backup policies (docs/EDITIONS.md) keeps
  // Core's own database snapshots only.
  const edition = useEdition(),
    policies = serves(edition, "backuppolicies"),
    shown = policies ? tabs : tabs.filter(([id]) => id === "core");
  const [linked, setLinked] = useState(linkedTab);
  const [tab, setTab] = useState<Tab>(
      policies ? (linked.tab ?? initial ?? "overview") : "core",
    ),
    [snapshotPolicy, setSnapshotPolicy] = useState("");
  useEffect(() => {
    if (!policies) return;
    const on = () => {
      const to = linkedTab();
      if (!to.tab) return;
      setLinked(to);
      setSnapshotPolicy("");
      setTab(to.tab);
    };
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, [policies]);
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[{ label: "Backup & Recovery" }, { label: "Backups" }]}
        title="Backups"
      />
      {serves(edition, "plugins") && <LegacyNotice />}
      {!policies && (
        <NotIncluded edition={edition}>
          Backups of your servers&rsquo; files, containers, machines and
          databases are part of the full {edition.family}, and of WeRecoverIt.{" "}
          {edition.product} keeps snapshots of its own database here.
        </NotIncluded>
      )}
      <Tabs
        label="Backup sections"
        tabs={shown.map(([id, label]) => ({ id, label }))}
        active={tab}
        onChange={(id) => {
          setSnapshotPolicy("");
          setTab(id as Tab);
        }}
      >
        {tab === "overview" && (
          <Overview
            server={server}
            onClearServer={onClearServer}
            onPolicies={() => setTab("policies")}
            onRepositories={() => setTab("repositories")}
            onSnapshots={(policy) => {
              setSnapshotPolicy(policy);
              setTab("snapshots");
            }}
          />
        )}
        {tab === "coverage" && <Coverage />}
        {tab === "policies" && (
          <Policies
            environments={environments}
            forServer={linked.server}
            onRepositories={() => setTab("repositories")}
          />
        )}
        {tab === "repositories" && <Repositories environments={environments} />}
        {tab === "snapshots" && (
          <Snapshots environments={environments} policy={snapshotPolicy} />
        )}
        {tab === "recovery" && <RecoveryPage environments={environments} />}
        {tab === "core" && <CoreDatabase />}
      </Tabs>
    </div>
  );
}

// CoreDatabase lists the snapshots of Core's database kept on Core, takes
// new ones and explains how to restore them.
function CoreDatabase() {
  const [data, setData] = useState<Overview | null>(null),
    [retention, setRetention] = useState(14),
    [job, setJob] = useState(""),
    [remove, setRemove] = useState<Snapshot | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      const d = await api<Overview>("/backups");
      setData(d);
      setRetention(d.settings.retention);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act<T>(fn: () => Promise<T>, done?: (v: T) => void) {
    setBusy(true);
    setNotice("");
    try {
      done?.(await fn());
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function save(e: FormEvent) {
    e.preventDefault();
    if (!data) return;
    void act(
      () =>
        api("/backups/settings", "PUT", {
          retention,
          version: data.settings.version,
        }),
      () => {
        setNotice("Backup retention saved. It applies after the next backup.");
        void load();
      },
    );
  }
  const latest = data?.snapshots[0];
  const schedules = data?.schedules.filter((s) => s.enabled) ?? [];
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <div className="toolbar">
        <HelpTip as="span" doc="backups" className="muted">
          Compressed snapshots of Core's database: every resource, setting,
          credential and history entry.
        </HelpTip>
        <button
          className="primary"
          disabled={busy}
          onClick={() =>
            void act(
              () => api<Job>("/backups", "POST"),
              (j) => setJob(j.id),
            )
          }
        >
          <DatabaseBackup size={17} />
          Back Up Now
        </button>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {data && (
        <>
          <section className="update-summary" aria-label="Backup summary">
            <div>
              <span>Latest snapshot</span>
              <strong>{latest ? formatDate(latest.created) : "—"}</strong>
              <small>
                {latest
                  ? `${formatTime(latest.created)} · ${size(latest.size)}`
                  : "No snapshot yet"}
              </small>
            </div>
            <div>
              <span>Kept on Core</span>
              <strong>{data.snapshots.length}</strong>
              <small>
                Newest {data.settings.retention} kept in {data.directory}
              </small>
            </div>
            <div>
              <span>Schedule</span>
              <strong>{schedules.length ? "On" : "Off"}</strong>
              <small>
                {schedules.length
                  ? `${schedules[0].name}: next ${formatDateTime(schedules[0].nextRun)}`
                  : "Add the backup step to a scheduled Procedure"}
              </small>
            </div>
          </section>
          {data.snapshots.length === 0 ? (
            <Empty
              title="No Snapshots Yet"
              action={
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    void act(
                      () => api<Job>("/backups", "POST"),
                      (j) => setJob(j.id),
                    )
                  }
                >
                  Back Up Now
                </button>
              }
            >
              Back up now, or wait for the daily backup Procedure to run.
            </Empty>
          ) : (
            <TableWrap>
              <table aria-label="Snapshots">
                <thead>
                  <tr>
                    <th>Snapshot</th>
                    <th>Size</th>
                    <th>Contents</th>
                    <th>Taken By</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {data.snapshots.map((s, i) => (
                    <tr key={s.name}>
                      <td>
                        <strong className="mono">{s.name}</strong>
                        <small>
                          {formatDateTime(s.created)}
                          {s.version && " · version " + s.version}
                        </small>
                      </td>
                      <td>{size(s.size)}</td>
                      <td>
                        {s.tables ? (
                          <small>
                            {s.tables} tables · {s.rows.toLocaleString()} rows
                          </small>
                        ) : (
                          <small className="muted">Unknown</small>
                        )}
                      </td>
                      <td>
                        <Badge tone={i === 0 ? "good" : "neutral"}>
                          {triggers[s.trigger] ?? "Copied in"}
                        </Badge>
                        {s.actor && <small>{s.actor}</small>}
                      </td>
                      <td>
                        <ActionGroup
                          target={s.name}
                          main={[
                            {
                              label: "Download",
                              icon: Download,
                              href: `/api/backups/${encodeURIComponent(s.name)}/download`,
                              download: s.name,
                              onSelect: () => {},
                            },
                          ]}
                          more={[
                            {
                              label: "Delete",
                              icon: Trash2,
                              danger: true,
                              onSelect: () => setRemove(s),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          <div className="settings-grid">
            <section className="panel">
              <h3>Retention</h3>
              <form onSubmit={save}>
                <SettingScope
                  scope="instance"
                  changed={!!data && retention !== data.settings.retention}
                />

                <Field
                  label="Snapshots to keep"
                  keepHint
                  hint="After each backup, older snapshots beyond this number are deleted from Core."
                >
                  <input
                    type="number"
                    min={1}
                    max={365}
                    value={retention}
                    onChange={(e) => setRetention(Number(e.target.value))}
                  />
                </Field>
                <div className="form-actions">
                  <button className="primary" disabled={busy}>
                    Save Retention
                  </button>
                </div>
              </form>
            </section>
            <section className="panel">
              <h3>Restore</h3>
              <p>
                Restoring replaces every table, so it runs from the command line
                while Core is stopped. With Docker Compose:
              </p>
              <pre className="log-output">
                {`docker compose stop app
docker compose run --rm --entrypoint wmi app \\
  admin database restore --latest
docker compose start app`}
              </pre>
              <p className="muted">
                <HelpTip as="span" doc="backups">
                  Name a snapshot instead of <code>--latest</code> to restore an
                  older one.
                </HelpTip>{" "}
                On another installation, also bring <code>master.key</code> from
                this data directory: saved credentials cannot be read without
                it.
              </p>
            </section>
          </div>
        </>
      )}
      {remove && (
        <Modal
          title={targetTitle("Delete", {
            kind: "Snapshot",
            names: [remove.name],
          })}
          onClose={() => setRemove(null)}
        >
          <p>
            <strong className="mono">{remove.name}</strong> is deleted from
            Core. Downloaded copies are not affected.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(
                  () =>
                    api(
                      `/backups/${encodeURIComponent(remove.name)}`,
                      "DELETE",
                    ),
                  () => {
                    setRemove(null);
                    setNotice("Snapshot deleted.");
                    void load();
                  },
                )
              }
            >
              Delete Snapshot
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
