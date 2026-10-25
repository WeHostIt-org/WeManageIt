import { useEffect, useState } from "react";
import { ArrowUpCircle, PackageCheck, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { upgradeRoute, type UpgradeRow } from "./UpgradeProgress";

type Eligibility = { eligible: boolean; reason: string; image: string };

export type Overview = {
  core: string;
  update: "available" | "current" | "unknown";
  latest: {
    version: string;
    url: string;
    releasedAt: string | null;
    checkedAt: string | null;
    error: string;
  };
  feed: string;
  autoCheck: boolean;
  version: number;
  // Whether Core can upgrade itself here, and its latest in-app upgrade.
  coreUpgrade: Eligibility;
  upgrade: UpgradeRow | null;
  agents: {
    id: string;
    name: string;
    version: string;
    platform: string;
    lastSeen: string;
    status: "current" | "behind" | "ahead" | "unknown";
    upgrade: Eligibility;
    lastUpgrade: UpgradeRow | null;
  }[];
};

const tones: Record<string, string> = {
  current: "good",
  behind: "warn",
  ahead: "neutral",
  unknown: "neutral",
  available: "warn",
};

const upgradeTones: Record<UpgradeRow["status"], string> = {
  running: "neutral",
  succeeded: "good",
  failed: "bad",
  "rolled-back": "warn",
  skipped: "neutral",
};

const stageWords: Record<UpgradeRow["stage"], string> = {
  queued: "queued",
  backup: "backing up",
  pull: "downloading",
  restart: "restarting",
  reconnect: "reconnecting",
  done: "done",
};

// Agents older than Core that can be upgraded from here.
const upgradable = (o: Overview) =>
  o.update !== "available"
    ? o.agents.filter(
        (a) =>
          a.upgrade.eligible &&
          (a.status === "behind" || a.status === "unknown") &&
          a.lastUpgrade?.status !== "running",
      )
    : [];

// Versions shows the version Core and each agent run, whether a newer
// release is published, and upgrades Core and agents on :latest in place.
export function Versions() {
  const [o, setO] = useState<Overview | null>(null),
    [feed, setFeed] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState<"core" | string[] | null>(null),
    [backup, setBackup] = useState(true);
  const load = () =>
    api<Overview>("/versions").then((v) => {
      setO(v);
      setFeed(v.feed);
    });
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  // Follow agent upgrades while they run.
  const agentsRunning = !!o?.agents.some(
    (a) => a.lastUpgrade?.status === "running",
  );
  useEffect(() => {
    if (!agentsRunning) return;
    const t = setInterval(() => void load().catch(() => {}), 3000);
    return () => clearInterval(t);
  }, [agentsRunning]);
  async function act(fn: () => Promise<Overview>, done: string) {
    setBusy(true);
    try {
      const v = await fn();
      setO(v);
      setFeed(v.feed);
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!o) return <ErrorBox error={error} />;
  const save = (autoCheck: boolean) =>
    act(
      () =>
        api<Overview>("/versions/settings", "PUT", {
          feed,
          autoCheck,
          version: o.version,
        }),
      "Saved.",
    );
  async function upgradeCore() {
    setBusy(true);
    try {
      const u = await api<UpgradeRow>("/versions/upgrade/core", "POST", {
        backup,
      });
      location.hash = upgradeRoute(u.id);
    } catch (e) {
      setError(message(e));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  }
  async function upgradeAgents(ids: string[]) {
    setBusy(true);
    try {
      await api("/versions/upgrade/agents", "POST", { ids });
      setConfirm(null);
      setNotice(
        ids.length > 1
          ? `Upgrading ${ids.length} agents, one at a time.`
          : "Upgrading the agent.",
      );
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  }
  const coreRunning = o.upgrade?.status === "running",
    canUpgradeCore =
      o.update === "available" && o.coreUpgrade.eligible && !coreRunning,
    agentTargets = upgradable(o),
    names = (ids: string[]) =>
      o.agents
        .filter((a) => ids.includes(a.id))
        .map((a) => a.name)
        .join(", ");
  return (
    <section className="panel" aria-label="Versions" id="versions">
      <h3>
        <PackageCheck size={20} />
        Versions
      </h3>
      <ErrorBox error={error || o.latest.error} />
      {notice && <p role="status">{notice}</p>}
      <p aria-label="Core version">
        Core runs <strong>{o.core}</strong>{" "}
        {o.update === "available" ? (
          <>
            <Badge tone="warn">{o.latest.version} available</Badge>{" "}
            {o.latest.url && (
              <a href={o.latest.url} target="_blank" rel="noreferrer">
                Release notes
              </a>
            )}
          </>
        ) : o.update === "current" ? (
          <Badge tone="good">up to date</Badge>
        ) : (
          <small className="muted">
            {o.latest.checkedAt ? "a development build" : "not checked yet"}
          </small>
        )}
        {o.latest.checkedAt && (
          <small className="muted">
            {" "}
            · checked {new Date(o.latest.checkedAt).toLocaleString()}
          </small>
        )}
      </p>
      {o.update === "available" && (
        <div className="upgrade-core">
          <div>
            <strong>Upgrade Core to {o.latest.version}</strong>
            <p className="muted small">
              {o.coreUpgrade.eligible
                ? "Core downloads the new image and restarts on it, usually within a minute. Servers keep their workloads running."
                : o.coreUpgrade.reason}
            </p>
          </div>
          {coreRunning && o.upgrade ? (
            <button
              onClick={() => (location.hash = upgradeRoute(o.upgrade!.id))}
            >
              Show Progress
            </button>
          ) : (
            <button
              className="primary"
              disabled={busy || !canUpgradeCore}
              onClick={() => setConfirm("core")}
            >
              <ArrowUpCircle size={17} />
              Upgrade Now
            </button>
          )}
        </div>
      )}
      {o.upgrade && o.upgrade.status !== "running" && (
        <p className="small">
          <Badge tone={upgradeTones[o.upgrade.status]}>
            {o.upgrade.status === "succeeded"
              ? `Upgraded from ${o.upgrade.from}`
              : o.upgrade.status === "rolled-back"
                ? "Upgrade rolled back"
                : "Upgrade failed"}
          </Badge>{" "}
          <span className="muted">{o.upgrade.detail}</span>{" "}
          <a href={upgradeRoute(o.upgrade.id)}>Log</a>
        </p>
      )}
      <p className="muted small">
        Upgrade Core first, then agents. Core and agents on the :latest image
        upgrade from here; others follow the upgrade guide (docs/UPGRADES.md).
      </p>
      <div className="form-grid">
        <Field
          label="Release feed"
          hint="An https latest-release API (GitLab or GitHub). Checking sends nothing about this installation."
        >
          <input value={feed} onChange={(e) => setFeed(e.target.value)} />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={o.autoCheck}
          disabled={busy}
          onChange={(e) => void save(e.target.checked)}
        />
        Check for a new release daily
      </label>
      <div className="button-row">
        <button disabled={busy} onClick={() => void save(o.autoCheck)}>
          Save Feed
        </button>
        <button
          disabled={busy || !o.feed}
          onClick={() =>
            void act(() => api<Overview>("/versions/check", "POST"), "Checked.")
          }
        >
          Check Now
        </button>
        {agentTargets.length > 1 && (
          <button
            disabled={busy || agentsRunning}
            onClick={() => setConfirm(agentTargets.map((a) => a.id))}
          >
            <ArrowUpCircle size={17} />
            Upgrade {agentTargets.length} Agents
          </button>
        )}
      </div>
      {o.agents.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Agent versions">
            <thead>
              <tr>
                <th>SERVER</th>
                <th>VERSION</th>
                <th>PLATFORM</th>
                <th />
                <th />
              </tr>
            </thead>
            <tbody>
              {o.agents.map((a) => {
                const u = a.lastUpgrade,
                  can = agentTargets.some((t) => t.id === a.id);
                return (
                  <tr key={a.id}>
                    <td>{a.name}</td>
                    <td className="mono">{a.version || "not reported"}</td>
                    <td className="mono">{a.platform}</td>
                    <td>
                      {u?.status === "running" ? (
                        <Badge tone="neutral">
                          Upgrading · {stageWords[u.stage]}
                        </Badge>
                      ) : u && u.status !== "succeeded" ? (
                        <span title={u.detail}>
                          <Badge tone={upgradeTones[u.status]}>
                            {u.status === "rolled-back"
                              ? "upgrade rolled back"
                              : u.status === "skipped"
                                ? "upgrade skipped"
                                : "upgrade failed"}
                          </Badge>
                        </span>
                      ) : (
                        <Badge tone={tones[a.status]}>
                          {a.status === "behind"
                            ? "older than Core"
                            : a.status === "ahead"
                              ? "newer than Core"
                              : a.status}
                        </Badge>
                      )}
                    </td>
                    <td>
                      {can ? (
                        <button
                          disabled={busy || agentsRunning}
                          onClick={() => setConfirm([a.id])}
                        >
                          Upgrade
                        </button>
                      ) : a.status === "behind" && !a.upgrade.eligible ? (
                        <small className="muted">{a.upgrade.reason}</small>
                      ) : a.status === "behind" && o.update === "available" ? (
                        <small className="muted">Upgrade Core first</small>
                      ) : null}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {confirm === "core" && (
        <Modal
          title={`Upgrade Core to ${o.latest.version}?`}
          onClose={() => setConfirm(null)}
        >
          <p>
            Core downloads {o.coreUpgrade.image || "the new image"}, then
            restarts on it. WeManageIt is unavailable for about a minute;
            servers and their workloads keep running, and scheduled work runs
            when Core is back. If the new version does not become healthy, the
            current one is restored.
          </p>
          {o.latest.url && (
            <p>
              <a href={o.latest.url} target="_blank" rel="noreferrer">
                Read the release notes
              </a>{" "}
              before upgrading.
            </p>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={backup}
              onChange={(e) => setBackup(e.target.checked)}
            />
            Back up the Core database first (recommended: migrations only run
            forward)
          </label>
          <div className="button-row">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => void upgradeCore()}
            >
              Upgrade Core
            </button>
          </div>
        </Modal>
      )}
      {Array.isArray(confirm) && (
        <Modal
          title={
            confirm.length > 1
              ? `Upgrade ${confirm.length} Agents?`
              : `Upgrade ${names(confirm)}?`
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            {confirm.length > 1
              ? `${names(confirm)} upgrade one at a time; the rollout stops at the first that does not come back.`
              : "The agent restarts on the new image and reconnects, usually within a minute."}{" "}
            Workloads on the servers keep running. An agent that does not become
            healthy is put back on its current version.
          </p>
          <div className="button-row">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => void upgradeAgents(confirm)}
            >
              Upgrade
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

const dismissedKey = "wmi.update.dismissed";

// UpdateNotice is the header's note to administrators that a release can be
// installed from here, until they dismiss it for that release.
export function UpdateNotice({ onOpen }: { onOpen: () => void }) {
  const [o, setO] = useState<Overview | null>(null),
    [dismissed, setDismissed] = useState(() => {
      try {
        return localStorage.getItem(dismissedKey) ?? "";
      } catch {
        return "";
      }
    });
  useEffect(() => {
    const load = () =>
      void api<Overview>("/versions").then(setO, () => setO(null));
    load();
    const t = setInterval(load, 60 * 60 * 1000);
    return () => clearInterval(t);
  }, []);
  if (!o) return null;
  if (o.upgrade?.status === "running")
    return (
      <span className="update-notice">
        <button onClick={() => (location.hash = upgradeRoute(o.upgrade!.id))}>
          <ArrowUpCircle size={16} />
          <span>Upgrade in Progress</span>
        </button>
      </span>
    );
  const core = o.update === "available" && o.coreUpgrade.eligible,
    agents = upgradable(o).length,
    key = core ? o.latest.version : agents ? "agents:" + o.core : "";
  if (!key || dismissed === key) return null;
  const label = core
    ? `Update available: ${o.latest.version}`
    : `${agents} agent${agents > 1 ? "s" : ""} can be upgraded`;
  return (
    <span className="update-notice">
      <button onClick={onOpen} title={label}>
        <ArrowUpCircle size={16} />
        <span className="update-notice-label">{label}</span>
      </button>
      <button
        className="icon-button"
        aria-label="Dismiss the update notice"
        onClick={() => {
          try {
            localStorage.setItem(dismissedKey, key);
          } catch {
            // The notice comes back on the next visit.
          }
          setDismissed(key);
        }}
      >
        <X size={14} />
      </button>
    </span>
  );
}
