import { useEffect, useRef, useState } from "react";
import {
  AlertTriangle,
  ArrowUpCircle,
  Check,
  CircleAlert,
  LoaderCircle,
  X,
} from "lucide-react";
import { api } from "../../lib/api";
import { Brand } from "../../components/ui";
import { settingsHash } from "../../lib/settings-catalog";
import {
  MaintenanceSteps,
  readMaintenance,
  type Maintenance,
} from "../../components/DatabaseMaintenance";
import { currentEdition } from "../../lib/edition";

// An in-app upgrade of Core or an agent, as /api/versions/upgrades/{id}
// reports it.
export type UpgradeRow = {
  id: string;
  kind: "core" | "agent";
  target: string;
  name: string;
  from: string;
  to: string;
  status: "running" | "succeeded" | "failed" | "rolled-back" | "skipped";
  stage:
    | "queued"
    | "backup"
    | "pull"
    | "download"
    | "restart"
    | "reconnect"
    | "done";
  detail: string;
  log: string;
  startedAt: string;
  finishedAt: string | null;
};

// The hash route of the progress page for a Core upgrade.
export const upgradeRoute = (id: string) => "#/upgrade/" + id;
export const upgradeFromLocation = () =>
  /^#\/upgrade\/([0-9a-f-]{36})$/.exec(location.hash)?.[1];

type Readiness = { status: string; version: string };
type Step = { key: string; label: string; detail: string };

const POLL = 2000;
// After this long the page says so and shows the manual recovery steps.
const SLOW = 8 * 60 * 1000;

async function readiness(): Promise<Readiness | null> {
  try {
    const r = await fetch("/readyz", { cache: "no-store" });
    return (await r.json()) as Readiness;
  } catch {
    return null;
  }
}

// UpgradeProgress fills the window while Core upgrades itself: the old Core
// backs up and downloads, then stops; the page waits through the restart
// and reloads into the new version.
export function UpgradeProgress({ id }: { id: string }) {
  const [row, setRow] = useState<UpgradeRow | null>(null),
    [ready, setReady] = useState<Readiness | null>(null),
    [unreachable, setUnreachable] = useState(false),
    [started] = useState(() => Date.now()),
    [now, setNow] = useState(() => Date.now()),
    [error, setError] = useState(""),
    // The new Core updates its database before it starts (pgmaint).
    [database, setDatabase] = useState<Maintenance | null>(null),
    // Core answered with the new version, ready: success even if the
    // upgrade record has not been finished yet.
    newRunning = useRef(false),
    target = useRef("");

  useEffect(() => {
    let stopped = false;
    async function tick() {
      const [u, r] = await Promise.all([
        api<UpgradeRow>("/versions/upgrades/" + id).then(
          (v) => v,
          (e: unknown) => {
            if (e instanceof Error && /not found/i.test(e.message))
              setError("This upgrade is not known to Core.");
            return null;
          },
        ),
        readiness(),
      ]);
      if (stopped) return;
      if (u) {
        setRow(u);
        target.current = u.to;
      }
      setReady(r);
      setDatabase(r?.status === "migrating" ? await readMaintenance() : null);
      setUnreachable(!u && !r);
      setNow(Date.now());
      if (
        r &&
        target.current &&
        r.version === target.current &&
        r.status === "ready"
      )
        newRunning.current = true;
    }
    void tick();
    const t = setInterval(() => void tick(), POLL);
    return () => {
      stopped = true;
      clearInterval(t);
    };
  }, [id]);

  const status = row?.status ?? "running",
    to = row?.to || "the new version",
    succeeded =
      status === "succeeded" || (status === "running" && newRunning.current),
    finished = succeeded || (status !== "running" && !!row);

  // Load the new version's interface once it runs.
  useEffect(() => {
    if (!succeeded) return;
    const t = setTimeout(() => {
      location.hash = settingsHash("platform", "versions");
      location.reload();
    }, 4000);
    return () => clearTimeout(t);
  }, [succeeded]);

  const steps: Step[] = [
    ...(row?.log.includes("Backing up the Core database") ||
    row?.stage === "backup"
      ? [
          {
            key: "backup",
            label: "Back up the database",
            detail: "A snapshot to restore if the new version misbehaves.",
          },
        ]
      : []),
    {
      key: "pull",
      label: `Download ${to}`,
      detail: "Pulling the new image while Core keeps running.",
    },
    {
      key: "restart",
      label: "Restart Core",
      detail: "The previous container stops and the new one starts.",
    },
    {
      key: "start",
      label: "Start the new version",
      detail: "Database migrations run, then Core reports ready.",
    },
  ];
  // Where the upgrade is: the record says until Core stops, then readiness.
  let current = steps.findIndex((s) => s.key === row?.stage);
  if (row?.stage === "restart" || row?.stage === "done" || current < 0)
    current = steps.findIndex((s) => s.key === "restart");
  if (row?.stage === "restart" && ready && ready.version === row.to)
    current = steps.length - 1;
  if (succeeded) current = steps.length;
  if (!row) current = -1;

  const elapsed = Math.max(0, Math.round((now - started) / 1000)),
    migrating = ready?.status === "migrating" && !!database?.active,
    // A database update reports its own progress, however long it takes.
    slow = now - started > SLOW && !finished && !migrating;

  let headline = `Upgrading ${currentEdition().product} to ${to}`,
    lede =
      "Keep this page open. Your Servers and their workloads keep running; Core is unavailable for about a minute while it restarts.";
  if (succeeded) {
    headline = `${currentEdition().product} ${to} is running`;
    lede = "Upgrade complete. Loading the new version…";
  } else if (status === "rolled-back") {
    headline = "The upgrade was rolled back";
    lede = `${row?.detail} Core runs ${row?.from} again; nothing else changed.`;
  } else if (status === "failed") {
    headline = "The upgrade did not complete";
    lede = row?.detail || "See the log below.";
  } else if (row?.stage === "restart" && unreachable) {
    lede =
      "Core is restarting. This page reconnects by itself as soon as the new version answers.";
  } else if (migrating) {
    lede = `Core ${ready?.version} is updating its database before it starts. Your Servers and their workloads keep running.`;
  } else if (row?.stage === "restart" && ready && ready.status !== "ready") {
    lede = `Core ${ready.version} is starting and finishing its checks.`;
  }

  const tone = succeeded
    ? "good"
    : status === "failed"
      ? "bad"
      : status === "rolled-back"
        ? "warn"
        : "busy";

  return (
    <div className="upgrade-page" data-tone={tone}>
      <div className="upgrade-card" role="main" aria-labelledby="upgrade-title">
        <Brand />
        <div className="upgrade-mark" aria-hidden="true">
          {tone === "good" ? (
            <Check size={30} />
          ) : tone === "bad" ? (
            <X size={30} />
          ) : tone === "warn" ? (
            <AlertTriangle size={30} />
          ) : (
            <ArrowUpCircle size={30} className="upgrade-pulse" />
          )}
        </div>
        <h1 id="upgrade-title">{headline}</h1>
        <p className="upgrade-lede" aria-live="polite">
          {error || lede}
        </p>
        {row && (
          <p className="upgrade-versions">
            <span className="mono">{row.from}</span>
            <span aria-hidden="true">→</span>
            <span className="mono">{row.to}</span>
          </p>
        )}
        <ol className="upgrade-steps" aria-label="Upgrade steps">
          {steps.map((s, i) => {
            const state =
              i < current
                ? "done"
                : i === current && !finished
                  ? "active"
                  : i === current && status !== "running"
                    ? "failed"
                    : "pending";
            return (
              <li key={s.key} data-state={state}>
                <span className="upgrade-step-icon" aria-hidden="true">
                  {state === "done" ? (
                    <Check size={16} />
                  ) : state === "active" ? (
                    <LoaderCircle size={16} className="spin" />
                  ) : state === "failed" ? (
                    <CircleAlert size={16} />
                  ) : null}
                </span>
                <span>
                  <strong>{s.label}</strong>
                  <small>{s.detail}</small>
                </span>
                <span className="sr-only">
                  {state === "done"
                    ? "Done"
                    : state === "active"
                      ? "In progress"
                      : state === "failed"
                        ? "Failed"
                        : "Waiting"}
                </span>
              </li>
            );
          })}
        </ol>
        {migrating && database?.steps && (
          <section aria-label="Database update">
            <h2 className="small">Updating the Database</h2>
            <MaintenanceSteps steps={database.steps} />
          </section>
        )}
        {!finished && (
          <p className="upgrade-elapsed muted small">
            {Math.floor(elapsed / 60)}:{String(elapsed % 60).padStart(2, "0")}{" "}
            elapsed
          </p>
        )}
        {slow && (
          <div className="upgrade-slow" role="status">
            <strong>This is taking longer than usual.</strong>
            <p>
              On the Docker host, <code>docker ps -a</code> shows the{" "}
              <code>wmi-upgrade-*</code> helper and Core&apos;s containers;{" "}
              <code>docker logs</code> on the helper says where it is. If Core
              does not come back, start the previous container (named{" "}
              <code>wmi-backup-*</code>) again, or follow the recovery steps in
              the upgrade guide.
            </p>
          </div>
        )}
        {row?.log && (
          <details className="upgrade-log" open={status !== "running"}>
            <summary>Upgrade Log</summary>
            <pre className="mono">{row.log}</pre>
          </details>
        )}
        {finished && !succeeded && (
          <button
            className="primary"
            onClick={() => {
              location.hash = settingsHash("platform", "versions");
              location.reload();
            }}
          >
            Back to Settings
          </button>
        )}
      </div>
    </div>
  );
}
