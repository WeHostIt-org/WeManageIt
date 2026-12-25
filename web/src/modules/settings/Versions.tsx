import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import {
  ArrowUpCircle,
  Copy,
  FileWarning,
  PackageCheck,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  StateIcon,
} from "../../components/ui";
import { useSettingsCard } from "./shell";
import { upgradeRoute, type UpgradeRow } from "./UpgradeProgress";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { helpLink } from "../../lib/help-docs";

type Eligibility = {
  eligible: boolean;
  reason: string;
  image: string;
  // How an agent upgrades: its container image, or the system service
  // replacing its own binary.
  method?: "container" | "native";
  // Core: the upgrade also adds a Valkey container, and where.
  valkey?: string;
};

export type Overview = {
  core: string;
  // Core's version is not a release (dev, 0.0.0-git.*).
  development: boolean;
  update: "available" | "current" | "unknown";
  latest: {
    version: string;
    url: string;
    releasedAt: string | null;
    checkedAt: string | null;
    error: string;
  };
  feed: string;
  // An access token for the feed is stored (never returned).
  tokenSet: boolean;
  autoCheck: boolean;
  version: number;
  // Whether Core can upgrade itself here, and its latest in-app upgrade.
  coreUpgrade: Eligibility;
  upgrade: UpgradeRow | null;
  // Whether agents can be upgraded from here at all (they need the signed
  // release for Core's version, from the feed).
  agentUpgrade: Eligibility;
  // What Core last did to its bundled database container: moved it to the
  // pgvector image, or failed to. notice: the Compose file still names the
  // previous image.
  database: {
    status: "switched" | "failed";
    image: string;
    from: string;
    detail: string;
    at: string;
    notice: { container: string; image: string; fileImage: string } | null;
  } | null;
  // An in-app upgrade added Valkey; the Compose file lacks the valkey service.
  // acknowledgedUntil: this administrator put it out of their header.
  valkeyNotice: {
    container: string;
    file: string;
    service: string;
    acknowledgedUntil: string | null;
  } | null;
  agents: {
    id: string;
    name: string;
    version: string;
    platform: string;
    lastSeen: string;
    status: "current" | "behind" | "ahead" | "unknown";
    // What Core does that this older agent cannot.
    missing: string[];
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
  download: "sending the release",
  restart: "restarting",
  reconnect: "reconnecting",
  done: "done",
};

// sentence ends a reason from Core with a full stop.
const sentence = (s: string) => (s && !/[.!?]$/.test(s) ? s + "." : s);

// Agents older than Core that can be upgraded from here.
const upgradable = (o: Overview) =>
  o.update !== "available" && o.agentUpgrade?.eligible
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
    [token, setToken] = useState(""),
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
  const live = useSettingsCard(
    "versions",
    ["api:/versions"],
    load,
    !!o && (feed !== o.feed || token !== ""),
  );
  // Follow agent upgrades while they run.
  const agentsRunning = !!o?.agents.some(
    (a) => a.lastUpgrade?.status === "running",
  );
  useEffect(() => {
    if (!agentsRunning) return;
    return poll(() => void load().catch(() => {}), 3000);
  }, [agentsRunning]);
  async function act(
    fn: () => Promise<Overview>,
    done: string | ((v: Overview) => string),
  ) {
    setBusy(true);
    try {
      const v = await fn();
      setO(v);
      setFeed(v.feed);
      setNotice(typeof done === "string" ? done : done(v));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!o) return <ErrorBox error={error} />;
  const save = (autoCheck: boolean, clearToken = false) =>
    act(async () => {
      const v = await api<Overview>("/versions/settings", "PUT", {
        feed,
        autoCheck,
        version: o.version,
        token: clearToken ? "" : token,
        clearToken,
      });
      setToken("");
      return v;
    }, "Saved.");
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
    behind = o.agents.filter((a) => a.status === "behind"),
    lacking = [...new Set(behind.flatMap((a) => a.missing ?? []))],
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
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {o.latest.error && (
        <div className="error" role="alert" aria-label="Release check">
          <strong>Release check failed.</strong> {o.latest.error}
        </div>
      )}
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
            {o.development
              ? "a development build"
              : o.latest.error
                ? "newest release unknown"
                : "not checked yet"}
          </small>
        )}
        {o.latest.checkedAt && (
          <small className="muted">
            {" "}
            · checked {formatDateTime(o.latest.checkedAt)}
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
      {o.database?.notice && (
        <div
          className="notice database-image-notice state-surface state-warn"
          role="note"
          aria-label="Database image"
        >
          <StateIcon state="warn" size={18} />
          <div>
            <strong>Update compose.yaml&apos;s Database Image</strong>
            <p className="small">
              {currentEdition().product} moved its database to{" "}
              <code>{o.database.notice.image}</code>, but your compose.yaml
              still names <code>{o.database.notice.fileImage}</code>. Change the{" "}
              <code>db</code> service&apos;s <code>image:</code> line, or the
              next <code>docker compose pull</code> brings the old image back
              and the database is updated again.
            </p>
            <button
              type="button"
              className="primary"
              onClick={() =>
                void navigator.clipboard
                  .writeText(`    image: ${o.database!.notice!.image}`)
                  .then(
                    () => setNotice("Copied the image line."),
                    () => setNotice("The image line could not be copied."),
                  )
              }
            >
              <Copy size={16} />
              Copy Image Line
            </button>
          </div>
        </div>
      )}
      {o.valkeyNotice && (
        <div
          className="notice database-image-notice state-surface state-warn"
          role="note"
          aria-label="Valkey in the Compose file"
        >
          <StateIcon state="warn" size={18} />
          <div>
            <strong>Add Valkey to Your Compose File</strong>
            <p className="small">
              The upgrade added Valkey (<code>{o.valkeyNotice.container}</code>
              ), but{" "}
              {o.valkeyNotice.file ? (
                <code>{o.valkeyNotice.file}</code>
              ) : (
                "your Compose file"
              )}{" "}
              does not have the <code>valkey</code> service. Add it, with the{" "}
              <code>app</code> service&apos;s Valkey lines, before the next{" "}
              <code>docker compose up</code>, or Core is recreated without
              Valkey and does not start.
            </p>
            <div className="button-row">
              <button
                type="button"
                className="primary"
                onClick={() =>
                  void navigator.clipboard
                    .writeText(o.valkeyNotice!.service)
                    .then(
                      () => setNotice("Copied the valkey service."),
                      () =>
                        setNotice("The valkey service could not be copied."),
                    )
                }
              >
                <Copy size={16} />
                Copy Valkey Service
              </button>
              <a
                href={helpLink(
                  "settings.versions",
                  "Valkey and in-app upgrades",
                )}
              >
                What to Add
              </a>
            </div>
          </div>
        </div>
      )}
      {o.database?.status === "failed" && (
        <p className="small" aria-label="Database image">
          <Badge tone="warn">pgvector not installed</Badge>{" "}
          <span className="muted">
            Core could not move its database to {o.database.image}:{" "}
            {o.database.detail}. The previous database was kept, and vector
            stores use exact search. Core tries again with the next version.
          </span>
        </p>
      )}
      <HelpTip doc="settings.versions" className="muted small">
        Upgrade Core first, then agents. Pinned images, other binary installs
        and Kubernetes agents are upgraded where they&apos;re deployed.
      </HelpTip>
      {behind.length > 0 && (
        <div className="notice versions-agents" aria-label="Agent upgrades">
          <strong>
            {behind.length === 1
              ? "1 Agent is older than Core."
              : `${behind.length} Agents are older than Core.`}
          </strong>{" "}
          {lacking.length > 0 &&
            `Until they're upgraded, their servers don't have: ${lacking.join(", ")}. `}
          {o.agentUpgrade?.eligible
            ? agentTargets.length > 0
              ? `${agentTargets.length === behind.length ? "All of them" : `${agentTargets.length} of them`} can be upgraded from here.`
              : "None of them can be upgraded from here; the table says why."
            : sentence(o.agentUpgrade?.reason ?? "")}
        </div>
      )}
      <div className="form-grid">
        <Field
          helpDoc="settings.versions"
          label="Release Feed"
          hint="An https latest-release API (GitLab or GitHub). Checking sends nothing about this installation."
        >
          <input value={feed} onChange={(e) => setFeed(e.target.value)} />
        </Field>
        <Field
          helpDoc="settings.versions"
          label="Access Token"
          hint={
            o.tokenSet
              ? "Stored. Enter a new one to replace it."
              : "Only for a private project: a GitLab token with read_api scope, or a GitHub token."
          }
        >
          <input
            type="password"
            value={token}
            placeholder={o.tokenSet ? "••••••••" : ""}
            onChange={(e) => setToken(e.target.value)}
            autoComplete="new-password"
          />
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
        <Button
          busyLabel="Saving…"
          disabled={busy}
          onClick={() => save(o.autoCheck)}
        >
          Save Feed
        </Button>
        {o.tokenSet && (
          <Button
            busyLabel="Removing…"
            disabled={busy}
            onClick={() => save(o.autoCheck, true)}
          >
            Remove Token
          </Button>
        )}
        <button
          disabled={busy || !o.feed}
          onClick={() =>
            void act(
              () => api<Overview>("/versions/check", "POST"),
              (v) => (v.latest.error ? "" : "Checked."),
            )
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
        <table aria-label="Agent versions" className="versions-agents-table">
          <thead>
            <tr>
              <th>Server</th>
              <th>Version</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {o.agents.map((a) => {
              const u = a.lastUpgrade,
                can = agentTargets.some((t) => t.id === a.id);
              return (
                <tr key={a.id}>
                  <td>{a.name}</td>
                  <td>
                    <span className="mono">{a.version || "not reported"}</span>
                    {a.platform && (
                      <small className="muted mono">{a.platform}</small>
                    )}
                    {a.upgrade.method === "native" && (
                      <small className="muted">System service</small>
                    )}
                  </td>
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
                    {can ? (
                      <button
                        className="small"
                        disabled={busy || agentsRunning}
                        onClick={() => setConfirm([a.id])}
                      >
                        Upgrade
                      </button>
                    ) : a.status === "behind" && !a.upgrade.eligible ? (
                      <small className="muted">{a.upgrade.reason}</small>
                    ) : null}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      {confirm === "core" && (
        <Modal
          title={`Upgrade Core to ${o.latest.version}?`}
          onClose={() => setConfirm(null)}
        >
          <p>
            Core downloads {o.coreUpgrade.image || "the new image"}, then
            restarts on it. {currentEdition().product} is unavailable for about
            a minute; servers and their workloads keep running, and scheduled
            work runs when Core is back. If the new version does not become
            healthy, the current one is restored.
          </p>
          {o.coreUpgrade.valkey && (
            <p className="notice" role="note" aria-label="Valkey">
              {o.coreUpgrade.valkey}
            </p>
          )}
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
            <Button
              busyLabel="Upgrading…"
              className="primary"
              disabled={busy}
              onClick={() => upgradeCore()}
            >
              Upgrade Core
            </Button>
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
              : o.agents.find((a) => a.id === confirm[0])?.upgrade.method ===
                  "native"
                ? "The agent checks the signed release, replaces its binary and restarts its service, usually within a minute."
                : "The agent restarts on the new image and reconnects, usually within a minute."}{" "}
            Workloads on the servers keep running. An agent that does not become
            healthy is put back on its current version: a system service gets
            its previous binary back if it does not reach Core within 5 minutes.
          </p>
          <div className="button-row">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <Button
              busyLabel="Upgrading…"
              className="primary"
              disabled={busy}
              onClick={() => upgradeAgents(confirm)}
            >
              Upgrade
            </Button>
          </div>
        </Modal>
      )}
    </section>
  );
}

const dismissedKey = "wmi.update.dismissed";

export type UpdateNews = {
  label: string;
  // tip is the button's title; short keeps the label in a narrow top bar.
  tip?: string;
  short?: boolean;
  open: () => void;
  dismiss?: () => void;
};

/** useUpdateNotice is what administrators are told about versions: an
 * upgrade that runs, or a release that can be installed from here, until
 * they dismiss it for that release. compose is something to add to the
 * Compose file: it stays until the file has it, and acknowledging it puts
 * it out of this person's header for seven days, wherever they sign in. */
export function useUpdateNotice(onOpen: () => void): {
  notice: UpdateNews | null;
  // failed: the last acknowledgement was not saved.
  compose: {
    open: () => void;
    acknowledge: () => void;
    failed: boolean;
  } | null;
} {
  const [o, setO] = useState<Overview | null>(null),
    [failed, setFailed] = useState(false),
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
    return poll(load, 60 * 60 * 1000);
  }, []);
  const compose =
    o?.valkeyNotice && !o.valkeyNotice.acknowledgedUntil
      ? {
          open: onOpen,
          failed,
          acknowledge: () => {
            setFailed(false);
            api<{ acknowledgedUntil: string }>(
              "/versions/valkey-notice/acknowledge",
              "POST",
            ).then(
              ({ acknowledgedUntil }) =>
                setO(
                  (v) =>
                    v && {
                      ...v,
                      valkeyNotice: v.valkeyNotice && {
                        ...v.valkeyNotice,
                        acknowledgedUntil,
                      },
                    },
                ),
              () => setFailed(true),
            );
          },
        }
      : null;
  if (!o) return { notice: null, compose };
  if (o.upgrade?.status === "running")
    return {
      compose,
      notice: {
        label: "Upgrade in Progress",
        short: true,
        open: () => (location.hash = upgradeRoute(o.upgrade!.id)),
      },
    };
  const core = o.update === "available" && o.coreUpgrade.eligible,
    agents = upgradable(o).length,
    key = core ? o.latest.version : agents ? "agents:" + o.core : "";
  if (!key || dismissed === key) return { notice: null, compose };
  const label = core
    ? `Update available: ${o.latest.version}`
    : `${agents} agent${agents > 1 ? "s" : ""} can be upgraded`;
  return {
    compose,
    notice: {
      label,
      tip: label,
      open: onOpen,
      dismiss: () => {
        try {
          localStorage.setItem(dismissedKey, key);
        } catch {
          // The notice comes back on the next visit.
        }
        setDismissed(key);
      },
    },
  };
}

export const composeTitle = "Add Valkey to Your Compose File";
export const acknowledgeLabel = "Acknowledge For 7 Days";
export const acknowledgeFailed = "Could Not Be Saved, Try Again";

// UpdateNotice is those notices in the classic header, one at a time: the
// Compose file's is an icon, since it stays for days.
export function UpdateNotice({ onOpen }: { onOpen: () => void }) {
  const { notice, compose } = useUpdateNotice(onOpen);
  if (compose)
    return (
      <span className="update-notice">
        <button
          onClick={compose.open}
          aria-label={composeTitle}
          title={composeTitle}
        >
          <FileWarning size={16} aria-hidden="true" />
        </button>
        <button
          className="icon-button"
          aria-label={acknowledgeLabel}
          title={acknowledgeLabel}
          onClick={compose.acknowledge}
        >
          <X size={14} />
        </button>
        {compose.failed && <span role="alert">{acknowledgeFailed}</span>}
      </span>
    );
  if (!notice) return null;
  return (
    <span className="update-notice">
      <button onClick={notice.open} title={notice.tip}>
        <ArrowUpCircle size={16} />
        <span className={notice.short ? undefined : "update-notice-label"}>
          {notice.label}
        </span>
      </button>
      {notice.dismiss && (
        <button
          className="icon-button"
          aria-label="Dismiss the update notice"
          onClick={notice.dismiss}
        >
          <X size={14} />
        </button>
      )}
    </span>
  );
}
