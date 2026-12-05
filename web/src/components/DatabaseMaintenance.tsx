import { useEffect, useState } from "react";
import {
  AlertTriangle,
  Check,
  CircleAlert,
  Database,
  LoaderCircle,
  Minus,
  X,
} from "lucide-react";
import { Brand } from "./ui";
import { currentEdition } from "../lib/edition";

// What GET /api/maintenance answers while Core updates its database before
// starting (internal/pgmaint). It names no table, index or value.
export type MaintenanceProgress = {
  done: number;
  total: number;
  bytesDone: number;
  bytesTotal: number;
  etaSeconds: number;
};
export type MaintenanceStep = {
  key: string;
  label: string;
  status: "waiting" | "running" | "done" | "skipped" | "failed";
  detail: string;
  progress?: MaintenanceProgress;
};
export type Maintenance = {
  active: boolean;
  reason?: "pgvector" | "collation";
  version?: string;
  outcome?: "running" | "done" | "kept" | "failed";
  message?: string;
  startedAt?: string;
  finishedAt?: string | null;
  steps?: MaintenanceStep[];
};

const POLL = 2000;

export async function readMaintenance(): Promise<Maintenance | null> {
  try {
    const r = await fetch("/api/maintenance", {
      cache: "no-store",
      headers: { "X-WMI-Request": "1" },
      signal: AbortSignal.timeout(5000),
    });
    if (!r.ok) return null;
    return (await r.json()) as Maintenance;
  } catch {
    return null;
  }
}

export const bytes = (n: number) =>
  n >= 2 ** 30
    ? `${(n / 2 ** 30).toFixed(1)} GB`
    : n >= 2 ** 20
      ? `${Math.round(n / 2 ** 20)} MB`
      : `${Math.max(0, Math.round(n / 1024))} KB`;

const left = (s: number) =>
  s < 60
    ? "Less than a minute left"
    : s < 90 * 60
      ? `About ${Math.round(s / 60)} minute${Math.round(s / 60) === 1 ? "" : "s"} left`
      : `About ${Math.round(s / 3600)} hours left`;

const clock = (iso?: string) =>
  iso
    ? new Date(iso).toLocaleTimeString([], {
        hour: "2-digit",
        minute: "2-digit",
      })
    : "";

const minutes = (ms: number) => {
  const m = Math.round(ms / 60000);
  return m < 1 ? "less than a minute" : `${m} minute${m === 1 ? "" : "s"}`;
};

// MaintenanceSteps lists the steps, with a progress bar under the running
// one; the Upgrade Progress page shows it too.
export function MaintenanceSteps({ steps }: { steps: MaintenanceStep[] }) {
  return (
    <ol className="upgrade-steps" aria-label="Database update steps">
      {steps.map((s) => {
        const state =
          s.status === "running"
            ? "active"
            : s.status === "waiting"
              ? "pending"
              : s.status;
        const p = s.progress;
        const fraction = p
          ? p.bytesTotal > 0
            ? p.bytesDone / p.bytesTotal
            : p.total > 0
              ? p.done / p.total
              : null
          : null;
        return (
          <li key={s.key} data-state={state}>
            <span className="upgrade-step-icon" aria-hidden="true">
              {state === "done" ? (
                <Check size={16} />
              ) : state === "active" ? (
                <LoaderCircle size={16} className="spin" />
              ) : state === "failed" ? (
                <CircleAlert size={16} />
              ) : state === "skipped" ? (
                <Minus size={16} />
              ) : null}
            </span>
            <span>
              <strong>{s.label}</strong>
              {s.detail && <small>{s.detail}</small>}
              {state === "active" && p && (
                <>
                  <span
                    className="maintenance-bar"
                    role="progressbar"
                    aria-label={s.label}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={
                      fraction === null ? undefined : Math.round(fraction * 100)
                    }
                  >
                    <span
                      style={{
                        width:
                          fraction === null
                            ? "100%"
                            : `${Math.round(fraction * 100)}%`,
                      }}
                      data-indeterminate={fraction === null || undefined}
                    />
                  </span>
                  <span className="maintenance-meta">
                    <span>
                      {[
                        p.total > 0 && `${p.done} of ${p.total} indexes`,
                        p.bytesTotal > 0
                          ? `${bytes(p.bytesDone)} of ${bytes(p.bytesTotal)}`
                          : p.bytesDone > 0 && `${bytes(p.bytesDone)} written`,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </span>
                    {p.etaSeconds > 0 && <span>{left(p.etaSeconds)}</span>}
                  </span>
                </>
              )}
            </span>
            <span className="sr-only">
              {state === "done"
                ? "Done"
                : state === "active"
                  ? "In progress"
                  : state === "failed"
                    ? "Failed"
                    : state === "skipped"
                      ? "Skipped"
                      : "Waiting"}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

// DatabaseMaintenance fills the window, in place of sign-in or the
// workspace, while Core updates its database. Nobody can sign in meanwhile
// and nothing needs a decision, so it has no buttons; it updates every two
// seconds and opens WeManageIt when Core answers normally again.
export function DatabaseMaintenance({ initial }: { initial?: Maintenance }) {
  const [state, setState] = useState<Maintenance | null>(initial ?? null),
    [now, setNow] = useState(() => Date.now()),
    [restarting, setRestarting] = useState(false);

  useEffect(() => {
    let stopped = false;
    async function tick() {
      const m = await readMaintenance();
      if (stopped) return;
      setNow(Date.now());
      if (m?.active) {
        setState(m);
        setRestarting(false);
      } else if (m && !m.active) {
        // Core runs normally again.
        location.reload();
      } else {
        // Between the database update and the full start, Core does
        // not answer for a few seconds.
        setRestarting(true);
      }
    }
    void tick();
    const t = setInterval(() => void tick(), POLL);
    return () => {
      stopped = true;
      clearInterval(t);
    };
  }, []);

  const outcome = state?.outcome ?? "running",
    steps = state?.steps ?? [],
    started = state?.startedAt ? Date.parse(state.startedAt) : now,
    finished = state?.finishedAt ? Date.parse(state.finishedAt) : now;
  let headline = "Updating the Database",
    lede =
      state?.reason === "collation"
        ? `PostgreSQL now orders text differently, so ${currentEdition().product} rebuilds its text indexes. This runs once, by itself. Your Servers and their workloads keep running; ${currentEdition().product} opens here when it is done.`
        : `${currentEdition().product}${state?.version ? " " + state.version : ""} adds pgvector to its PostgreSQL. This runs once, by itself. Your Servers and their workloads keep running; ${currentEdition().product} opens here when it is done.`,
    tone = "busy";
  if (outcome === "done") {
    headline = "Database Updated";
    lede =
      state?.reason === "collation"
        ? `The text indexes are rebuilt. Opening ${currentEdition().product}…`
        : `PostgreSQL now has pgvector, and vector stores use indexed search. Opening ${currentEdition().product}…`;
    tone = "good";
  } else if (outcome === "kept") {
    headline = "Kept the Previous Database";
    lede = state?.message || "";
    tone = "warn";
  } else if (outcome === "failed") {
    headline = "The Database Update Failed";
    lede = state?.message || "Core's log says why.";
    tone = "bad";
  }

  return (
    <div className="upgrade-page" data-tone={tone}>
      <div
        className="upgrade-card"
        role="main"
        aria-labelledby="maintenance-title"
      >
        <Brand />
        <div className="upgrade-mark" aria-hidden="true">
          {tone === "good" ? (
            <Check size={30} />
          ) : tone === "bad" ? (
            <X size={30} />
          ) : tone === "warn" ? (
            <AlertTriangle size={30} />
          ) : (
            <Database size={30} className="upgrade-pulse" />
          )}
        </div>
        <h1 id="maintenance-title">{headline}</h1>
        <p className="upgrade-lede" role="status" aria-live="polite">
          {restarting && outcome !== "running"
            ? `${currentEdition().product} is starting; this page opens it as soon as it answers.`
            : lede}
        </p>
        <MaintenanceSteps steps={steps} />
        <p className="upgrade-elapsed muted small">
          {outcome === "running"
            ? `Started ${clock(state?.startedAt)} · ${minutes(now - started)} so far`
            : `Took ${minutes(finished - started)}`}
          {" · "}Details are in Core&apos;s log.
        </p>
      </div>
    </div>
  );
}
