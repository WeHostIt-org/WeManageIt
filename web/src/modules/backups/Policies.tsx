import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { parseBlock } from "../agents/agentOptions";
import { AgentOptionHint } from "../../components/AgentOptionBlock";
import {
  ArrowDown,
  ArrowUp,
  HeartPulse,
  History,
  Pencil,
  Play,
  Plus,
  ScanSearch,
  Trash2,
  X,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { ResourceHeader, Facts, Status } from "../../components/workspace";

type PreviewItem = {
  id: string;
  time: string;
  paths: string[];
  held?: boolean;
};
type RetentionPreview = {
  held: number;
  prune: boolean;
  destinations: {
    id: string;
    name: string;
    error?: string;
    reason?: string;
    keep: PreviewItem[];
    remove: PreviewItem[];
  }[];
};
import { useLive } from "../../lib/live";
import { currentEdition } from "../../lib/edition";
import { JobDialog, type Job } from "../jobs/Executions";
import type { Repository } from "./Repositories";
import Variables, { envOf, rowsOf, type Row } from "./Variables";
import { size } from "./format";
import { HealthcheckDialog, type HealthcheckStatus } from "./Healthcheck";
import {
  RecoverySourceFields,
  describeRecovery,
  recoveryDraftOf,
  recoveryKinds,
  recoverySourceOf,
  type RecoveryDraft,
  type RecoverySource,
} from "./recovery/SourceKinds";

type Source = RecoverySource & {
  name: string;
  kind: "path" | "volume" | "volumes" | "command" | "container" | "machine";
  paths?: string[];
  volume?: string;
  skip?: string[];
  command?: string;
  args?: string[];
  filename?: string;
  timeout?: number;
};
type Hook = {
  name: string;
  phase: "pre" | "post";
  command: string;
  args: string[];
  timeout: number;
  onFailure: "fail" | "continue";
};
type Run = {
  id: string;
  jobId: string;
  trigger: string;
  status: string;
  error: string;
  startedAt: string;
  finishedAt: string | null;
  added: string[];
  removed: string[];
  result?: {
    destinations: {
      name: string;
      status: string;
      error?: string;
      snapshots: { status: string; bytesAdded: number }[];
      retention?: {
        status: string;
        reason?: string;
        error?: string;
        kept: number;
        forgotten: string[];
        pruned?: boolean;
      };
    }[];
  };
};
export type Retention = {
  last?: number;
  hourly?: number;
  daily?: number;
  weekly?: number;
  monthly?: number;
  yearly?: number;
  prune?: boolean;
};
const keeps = [
  ["last", "Last"],
  ["hourly", "Hourly"],
  ["daily", "Daily"],
  ["weekly", "Weekly"],
  ["monthly", "Monthly"],
  ["yearly", "Yearly"],
] as const;
export type Policy = {
  id: string;
  healthcheck?: HealthcheckStatus | null;
  name: string;
  environmentId: string;
  server: string;
  enabled: boolean;
  sources: Source[];
  excludes: string[];
  hooks: Hook[];
  retention: Retention | null;
  recovery: { attempts: number; waitMinutes: number } | null;
  envKeys: string[];
  destinations: { repositoryId: string; name: string }[];
  schedule: string;
  timezone: string;
  nextRun: string | null;
  lastRun: Run | null;
  version: number;
};
type Item = {
  source: string;
  kind: string;
  target: string;
  protected: boolean;
  reason?: string;
};

const tones: Record<string, string> = {
  succeeded: "good",
  partial: "warn",
  failed: "bad",
  interrupted: "bad",
};
const kinds: Record<Source["kind"], string> = {
  path: "Files and directories",
  volume: "One Docker volume",
  volumes: "Every Docker volume",
  command: "Command output",
  ...recoveryKinds,
};
const lines = (s: string) =>
  s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

function describe(s: Source) {
  switch (s.kind) {
    case "path":
      return s.paths?.join(", ");
    case "volume":
      return "volume " + s.volume;
    case "volumes":
      return s.skip?.length
        ? `every volume except ${s.skip.join(", ")}`
        : "every volume";
    case "command":
      return `${s.command} → ${s.filename}`;
    case "container":
    case "machine":
      return describeRecovery(s.kind, s);
  }
}

// Draft is a source being edited, with list fields as text.
type Draft = {
  name: string;
  kind: Source["kind"];
  paths: string;
  volume: string;
  skip: string;
  command: string;
  args: string;
  filename: string;
  timeout: number;
  recovery: RecoveryDraft;
};
const draftOf = (s: Source): Draft => ({
  name: s.name,
  kind: s.kind,
  paths: (s.paths ?? []).join("\n"),
  volume: s.volume ?? "",
  skip: (s.skip ?? []).join("\n"),
  command: s.command ?? "",
  args: (s.args ?? []).join("\n"),
  filename: s.filename ?? "",
  timeout: s.timeout ?? 0,
  recovery: recoveryDraftOf(s),
});
const sourceOf = (d: Draft): Source => {
  switch (d.kind) {
    case "path":
      return { name: d.name, kind: d.kind, paths: lines(d.paths) };
    case "volume":
      return { name: d.name, kind: d.kind, volume: d.volume.trim() };
    case "volumes":
      return { name: d.name, kind: d.kind, skip: lines(d.skip) };
    case "command":
      return {
        name: d.name,
        kind: d.kind,
        command: d.command.trim(),
        args: lines(d.args),
        filename: d.filename.trim(),
        timeout: d.timeout,
      };
    case "container":
    case "machine":
      return {
        name: d.name,
        kind: d.kind,
        ...recoverySourceOf(d.kind, d.recovery, d.timeout),
      };
  }
};
type HookDraft = Omit<Hook, "args"> & { args: string };

function Editor({
  policy,
  servers,
  repositories,
  onClose,
  onSaved,
}: {
  policy: Policy | null;
  servers: Environment[];
  repositories: Repository[];
  onClose: () => void;
  onSaved: (warnings: string[]) => void;
}) {
  const [name, setName] = useState(policy?.name ?? ""),
    [server, setServer] = useState(
      policy?.environmentId ?? servers[0]?.id ?? "",
    ),
    [enabled, setEnabled] = useState(policy?.enabled ?? true),
    [sources, setSources] = useState<Draft[]>(
      (
        policy?.sources ?? [
          { name: "files", kind: "path", paths: [] } as Source,
        ]
      ).map(draftOf),
    ),
    [excludes, setExcludes] = useState((policy?.excludes ?? []).join("\n")),
    [hooks, setHooks] = useState<HookDraft[]>(
      (policy?.hooks ?? []).map((h) => ({ ...h, args: h.args.join("\n") })),
    ),
    [rows, setRows] = useState<Row[]>(rowsOf(policy?.envKeys ?? [])),
    [destinations, setDestinations] = useState<string[]>(
      policy?.destinations.map((d) => d.repositoryId) ??
        (repositories[0] ? [repositories[0].id] : []),
    ),
    [retention, setRetention] = useState<Retention>(policy?.retention ?? {}),
    [recover, setRecover] = useState(!!policy?.recovery),
    [attempts, setAttempts] = useState(policy?.recovery?.attempts ?? 2),
    [waitMinutes, setWaitMinutes] = useState(
      policy?.recovery?.waitMinutes ?? 30,
    ),
    [schedule, setSchedule] = useState(policy?.schedule ?? "0 2 * * *"),
    [timezone, setTimezone] = useState(
      policy?.timezone ??
        Intl.DateTimeFormat().resolvedOptions().timeZone ??
        "UTC",
    ),
    [items, setItems] = useState<Item[] | null>(null),
    [preview, setPreview] = useState<RetentionPreview | null>(null),
    [previewing, setPreviewing] = useState(false),
    [previewError, setPreviewError] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const setSource = (i: number, change: Partial<Draft>) =>
    setSources(sources.map((s, j) => (j === i ? { ...s, ...change } : s)));
  const setHook = (i: number, change: Partial<HookDraft>) =>
    setHooks(hooks.map((h, j) => (j === i ? { ...h, ...change } : h)));
  const move = (i: number, by: number) => {
    const next = [...destinations];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    setDestinations(next);
  };
  async function check() {
    setBusy(true);
    setItems(null);
    try {
      setItems(
        await api<Item[]>("/backup-policies/preview", "POST", {
          environmentId: server,
          sources: sources.map(sourceOf),
          excludes: lines(excludes),
        }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // previewRetention asks the server what the draft retention would keep
  // and forget in each repository now, without changing anything.
  async function previewRetention() {
    if (!policy) return;
    setPreviewing(true);
    setPreview(null);
    try {
      setPreview(
        await api<RetentionPreview>(
          `/backup-policies/${policy.id}/retention-preview`,
          "POST",
          {
            retention: keeps.some(([k]) => (retention[k] ?? 0) > 0)
              ? retention
              : null,
          },
        ),
      );
      setPreviewError("");
    } catch (err) {
      setPreviewError(message(err));
    } finally {
      setPreviewing(false);
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        environmentId: server,
        enabled,
        sources: sources.map(sourceOf),
        excludes: lines(excludes),
        hooks: hooks.map((h) => ({ ...h, args: lines(h.args) })),
        env: envOf(rows),
        destinations: destinations.map((repositoryId) => ({ repositoryId })),
        retention: keeps.some(([k]) => (retention[k] ?? 0) > 0)
          ? retention
          : null,
        recovery: recover ? { attempts, waitMinutes } : null,
        schedule,
        timezone,
        version: policy?.version ?? 0,
      };
      const saved = policy
        ? await api<{ warnings?: string[] }>(
            `/backup-policies/${policy.id}`,
            "PUT",
            body,
          )
        : await api<{ warnings?: string[] }>("/backup-policies", "POST", body);
      onSaved(saved.warnings ?? []);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const unused = repositories.filter((r) => !destinations.includes(r.id));
  const sections: [string, string][] = [
    ["policy-general", "General"],
    ["policy-sources", "Sources"],
    ["policy-destinations", "Destinations"],
    ["policy-schedule", "Schedule & retention"],
    ["policy-hooks", "Hooks & consistency"],
    ["policy-review", "Review"],
  ];
  const kept = keeps.filter(([k]) => (retention[k] ?? 0) > 0);
  const lockedDestinations = destinations
    .map((id) => repositories.find((r) => r.id === id))
    .filter((r) => !!r?.immutability);
  return (
    <div className="workspace-page policy-page">
      <ResourceHeader
        crumbs={[
          { label: "Backup & Recovery" },
          { label: "Policies", onClick: onClose },
          { label: policy ? policy.name : "New Policy" },
        ]}
        title={policy ? "Edit " + policy.name : "New Backup Policy"}
        kind="Backup policy"
        meta={
          policy
            ? `Version ${policy.version} · changes apply from the next run`
            : "Nothing runs until you save and the schedule or a Procedure starts it"
        }
      />
      <div className="sectioned">
        <nav className="section-index" aria-label="Policy sections">
          <ol>
            {sections.map(([id, label]) => (
              <li key={id}>
                <a
                  href={"#" + id}
                  onClick={(e) => {
                    e.preventDefault();
                    document
                      .getElementById(id)
                      ?.scrollIntoView({ block: "start" });
                    (
                      document
                        .getElementById(id)
                        ?.querySelector(
                          "input, select, textarea, button",
                        ) as HTMLElement | null
                    )?.focus({ preventScroll: true });
                  }}
                >
                  {label}
                </a>
              </li>
            ))}
          </ol>
        </nav>
        <form
          onSubmit={save}
          className="policy-editor sectioned-form"
          aria-label="Backup policy"
        >
          <ErrorBox error={error} />
          <section
            className="rpanel form-section"
            id="policy-general"
            aria-labelledby="policy-general-title"
          >
            <header>
              <h2 id="policy-general-title">General</h2>
            </header>
            <div className="rpanel-body">
              <div className="form-grid">
                <Field label="Name">
                  <input
                    value={name}
                    maxLength={60}
                    onChange={(e) => setName(e.target.value)}
                    required
                  />
                </Field>
                <Field
                  label="Server"
                  hint="restic runs here, through its agent started with -backups."
                >
                  <select
                    value={server}
                    onChange={(e) => setServer(e.target.value)}
                  >
                    {servers.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
              <label className="check">
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={(e) => setEnabled(e.target.checked)}
                />
                Enabled: runs on its schedule and from Procedures
              </label>
            </div>
          </section>
          <section
            className="rpanel form-section"
            id="policy-sources"
            aria-labelledby="policy-sources-title"
          >
            <header>
              <h2 id="policy-sources-title">Sources</h2>
            </header>
            <div className="rpanel-body">
              <p className="muted">
                Each source is its own snapshot in every repository. Paths are
                read as the agent sees them: when it runs in a container, mount
                them (and /var/lib/docker/volumes for volumes) at the same
                paths.
              </p>
              {sources.map((s, i) => (
                <fieldset className="backup-source" key={i}>
                  <legend>Source {i + 1}</legend>
                  <div className="form-grid">
                    <Field label="Source name">
                      <input
                        value={s.name}
                        onChange={(e) => setSource(i, { name: e.target.value })}
                        required
                      />
                    </Field>
                    <Field label="Kind">
                      <select
                        value={s.kind}
                        onChange={(e) =>
                          setSource(i, {
                            kind: e.target.value as Source["kind"],
                          })
                        }
                      >
                        {Object.entries(kinds).map(([k, label]) => (
                          <option key={k} value={k}>
                            {label}
                          </option>
                        ))}
                      </select>
                    </Field>
                  </div>
                  {s.kind === "path" && (
                    <Field
                      label="Paths"
                      hint="Absolute paths on the Server, one per line. With backup mounts on the agent, host paths such as C:/Data too."
                    >
                      <textarea
                        className="mono"
                        rows={3}
                        value={s.paths}
                        placeholder={"/srv/app\n/etc/nginx"}
                        onChange={(e) =>
                          setSource(i, { paths: e.target.value })
                        }
                      />
                    </Field>
                  )}
                  {s.kind === "volume" && (
                    <Field label="Volume">
                      <input
                        className="mono"
                        value={s.volume}
                        onChange={(e) =>
                          setSource(i, { volume: e.target.value })
                        }
                      />
                    </Field>
                  )}
                  {s.kind === "volumes" && (
                    <Field
                      label="Leave out"
                      hint="Volume names to skip, one per line. Volumes added later are included at the next run."
                    >
                      <textarea
                        className="mono"
                        rows={2}
                        value={s.skip}
                        onChange={(e) => setSource(i, { skip: e.target.value })}
                      />
                    </Field>
                  )}
                  {s.kind === "command" && (
                    <>
                      <div className="form-grid">
                        <Field
                          label="Command"
                          hint="Its standard output is streamed into the snapshot, such as a database dump. Needs -backup-commands."
                        >
                          <input
                            className="mono"
                            value={s.command}
                            placeholder="docker"
                            onChange={(e) =>
                              setSource(i, { command: e.target.value })
                            }
                          />
                        </Field>
                        <Field label="Saved as">
                          <input
                            className="mono"
                            value={s.filename}
                            placeholder="database.sql"
                            onChange={(e) =>
                              setSource(i, { filename: e.target.value })
                            }
                          />
                        </Field>
                      </div>
                      <div className="form-grid">
                        <Field label="Arguments" hint="One per line, no shell.">
                          <textarea
                            className="mono"
                            rows={3}
                            value={s.args}
                            placeholder={
                              "exec\npostgres\npg_dumpall\n-U\npostgres"
                            }
                            onChange={(e) =>
                              setSource(i, { args: e.target.value })
                            }
                          />
                        </Field>
                        <Field label="Timeout (seconds)" hint="0: no limit.">
                          <input
                            type="number"
                            min={0}
                            max={86400}
                            value={s.timeout}
                            onChange={(e) =>
                              setSource(i, { timeout: Number(e.target.value) })
                            }
                          />
                        </Field>
                      </div>
                    </>
                  )}
                  {(s.kind === "container" || s.kind === "machine") && (
                    <RecoverySourceFields
                      kind={s.kind}
                      draft={s.recovery}
                      timeout={s.timeout}
                      onChange={(p) =>
                        setSource(i, { recovery: { ...s.recovery, ...p } })
                      }
                      onTimeout={(t) => setSource(i, { timeout: t })}
                    />
                  )}
                  {sources.length > 1 && (
                    <button
                      type="button"
                      onClick={() =>
                        setSources(sources.filter((_, j) => j !== i))
                      }
                    >
                      <X size={16} />
                      Remove Source
                    </button>
                  )}
                </fieldset>
              ))}
              <div className="button-row">
                <button
                  type="button"
                  onClick={() =>
                    setSources([
                      ...sources,
                      draftOf({
                        name: "source-" + (sources.length + 1),
                        kind: "path",
                      }),
                    ])
                  }
                >
                  <Plus size={16} />
                  Add Source
                </button>
                <Button
                  busyLabel="Checking…"
                  type="button"
                  disabled={busy || !server}
                  onClick={() => check()}
                >
                  <ScanSearch size={16} />
                  Check Sources
                </Button>
              </div>
              {items && (
                <ul
                  className="plain-list source-check"
                  aria-label="Source check"
                >
                  {items.map((item, i) => (
                    <li key={i}>
                      <Badge
                        tone={
                          item.protected
                            ? "good"
                            : item.reason === "Left out by the policy"
                              ? "neutral"
                              : "warn"
                        }
                      >
                        {item.protected
                          ? "Protected"
                          : item.reason === "Left out by the policy"
                            ? "Left out"
                            : "Skipped"}
                      </Badge>{" "}
                      <span className="mono">{item.target}</span>{" "}
                      <small className="muted">
                        {item.source}
                        {item.reason &&
                          !parseBlock(item.reason) &&
                          " · " + item.reason}
                      </small>
                      {parseBlock(item.reason) && (
                        <AgentOptionHint text={item.reason} server={server} />
                      )}
                    </li>
                  ))}
                </ul>
              )}
              <Field
                label="Exclude"
                hint="restic patterns for files not to back up, one per line, such as *.tmp or /srv/app/cache."
              >
                <textarea
                  className="mono"
                  rows={2}
                  value={excludes}
                  onChange={(e) => setExcludes(e.target.value)}
                />
              </Field>
            </div>
          </section>
          <section
            className="rpanel form-section"
            id="policy-destinations"
            aria-labelledby="policy-destinations-title"
          >
            <header>
              <h2 id="policy-destinations-title">Destinations</h2>
            </header>
            <div className="rpanel-body">
              <p className="muted">
                Saved to in this order. Each is a separate copy; one failing
                does not stop the others, and the run then reports a partial
                backup.
              </p>
              <ol className="plain-list destinations" aria-label="Repositories">
                {destinations.map((id, i) => (
                  <li key={id}>
                    <span>
                      {i + 1}.{" "}
                      {repositories.find((r) => r.id === id)?.name ?? id}
                    </span>
                    <span className="button-row">
                      <button
                        type="button"
                        className="icon-button"
                        aria-label="Move up"
                        disabled={i === 0}
                        onClick={() => move(i, -1)}
                      >
                        <ArrowUp size={16} />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label="Move down"
                        disabled={i === destinations.length - 1}
                        onClick={() => move(i, 1)}
                      >
                        <ArrowDown size={16} />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={
                          "Remove " +
                          repositories.find((r) => r.id === id)?.name
                        }
                        onClick={() =>
                          setDestinations(destinations.filter((d) => d !== id))
                        }
                      >
                        <X size={16} />
                      </button>
                    </span>
                  </li>
                ))}
              </ol>
              {unused.length > 0 && (
                <Field label="Add repository">
                  <select
                    value=""
                    onChange={(e) =>
                      e.target.value &&
                      setDestinations([...destinations, e.target.value])
                    }
                  >
                    <option value="">Choose…</option>
                    {unused.map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.name}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
            </div>
          </section>
          <section
            className="rpanel form-section"
            id="policy-schedule"
            aria-labelledby="policy-schedule-title"
          >
            <header>
              <h2 id="policy-schedule-title">Schedule & Retention</h2>
            </header>
            <div className="rpanel-body">
              <h3>Retention</h3>
              <p className="muted">
                After each run, keep this many of the policy's snapshots of each
                source in each repository, and forget the rest. Nothing is
                forgotten in a repository a source was not saved to, or in
                append-only and object-locked storage. Leave every field empty
                to keep everything.
              </p>
              <div className="form-grid">
                {keeps.map(([k, label]) => (
                  <Field key={k} label={"Keep " + label.toLowerCase()}>
                    <input
                      type="number"
                      min={0}
                      max={10000}
                      value={retention[k] ?? ""}
                      onChange={(e) =>
                        setRetention({
                          ...retention,
                          [k]:
                            e.target.value === "" ? 0 : Number(e.target.value),
                        })
                      }
                    />
                  </Field>
                ))}
              </div>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!retention.prune}
                  onChange={(e) =>
                    setRetention({ ...retention, prune: e.target.checked })
                  }
                />
                Prune: remove the data only forgotten snapshots used (takes
                longer, and locks the repository meanwhile)
              </label>

              <h3>Interruptions</h3>
              <label className="check">
                <input
                  type="checkbox"
                  checked={recover}
                  onChange={(e) => setRecover(e.target.checked)}
                />
                Try again when the connection to the Server is lost during a
                backup
              </label>
              {recover && (
                <div className="form-grid">
                  <Field label="More attempts" hint="1–5.">
                    <input
                      type="number"
                      min={1}
                      max={5}
                      value={attempts}
                      onChange={(e) => setAttempts(Number(e.target.value))}
                    />
                  </Field>
                  <Field
                    label="Minutes to wait for reconnection"
                    hint="How long each attempt waits for the connection to return."
                  >
                    <input
                      type="number"
                      min={1}
                      max={1440}
                      value={waitMinutes}
                      onChange={(e) => setWaitMinutes(Number(e.target.value))}
                    />
                  </Field>
                </div>
              )}
              <p className="muted">
                Without this, an interrupted backup fails. Restores are never
                tried again, and neither is anything interrupted by restarting{" "}
                {currentEdition().product}.
              </p>

              <h3>Schedule</h3>
              <div className="form-grid">
                <Field
                  label="Cron schedule"
                  hint="Five fields: minute hour day month weekday. Empty: run only manually and from Procedures."
                >
                  <input
                    className="mono"
                    value={schedule}
                    onChange={(e) => setSchedule(e.target.value)}
                  />
                </Field>
                <Field label="Timezone">
                  <input
                    value={timezone}
                    onChange={(e) => setTimezone(e.target.value)}
                  />
                </Field>
              </div>
            </div>
          </section>
          <section
            className="rpanel form-section"
            id="policy-hooks"
            aria-labelledby="policy-hooks-title"
          >
            <header>
              <h2 id="policy-hooks-title">Hooks & Consistency</h2>
            </header>
            <div className="rpanel-body">
              <h3>Hooks</h3>
              <p className="muted">
                Commands on the Server before and after the backups, such as
                pausing an application. Post hooks always run, with
                WMI_BACKUP_STATUS set to succeeded, partial or failed. Recovery
                checks run only in restore tests, on the restored data at
                WMI_RESTORE_DIR (a path such as /srv/app at
                WMI_RESTORE_DIR/srv/app), such as importing a database dump into
                a throwaway container; exiting 0 passes. Needs -backup-commands.
              </p>
              {hooks.map((h, i) => (
                <fieldset className="backup-source" key={i}>
                  <legend>Hook {i + 1}</legend>
                  <div className="form-grid">
                    <Field label="Hook name">
                      <input
                        value={h.name}
                        onChange={(e) => setHook(i, { name: e.target.value })}
                      />
                    </Field>
                    <Field label="When">
                      <select
                        value={h.phase}
                        onChange={(e) =>
                          setHook(i, { phase: e.target.value as Hook["phase"] })
                        }
                      >
                        <option value="pre">Before the backup</option>
                        <option value="post">After the backup</option>
                        <option value="check">
                          On restored data, in restore tests (recovery check)
                        </option>
                      </select>
                    </Field>
                  </div>
                  <div className="form-grid">
                    <Field label="Hook command">
                      <input
                        className="mono"
                        value={h.command}
                        onChange={(e) =>
                          setHook(i, { command: e.target.value })
                        }
                      />
                    </Field>
                    <Field label="Hook arguments" hint="One per line.">
                      <textarea
                        className="mono"
                        rows={2}
                        value={h.args}
                        onChange={(e) => setHook(i, { args: e.target.value })}
                      />
                    </Field>
                  </div>
                  <div className="form-grid">
                    <Field label="Deadline (seconds)">
                      <input
                        type="number"
                        min={1}
                        max={86400}
                        value={h.timeout}
                        onChange={(e) =>
                          setHook(i, { timeout: Number(e.target.value) })
                        }
                      />
                    </Field>
                    <Field
                      label="If it fails"
                      hint="Before: stop the backup. After: fail the run."
                    >
                      <select
                        value={h.onFailure}
                        onChange={(e) =>
                          setHook(i, {
                            onFailure: e.target.value as Hook["onFailure"],
                          })
                        }
                      >
                        <option value="fail">Fail</option>
                        <option value="continue">Report and continue</option>
                      </select>
                    </Field>
                  </div>
                  <button
                    type="button"
                    onClick={() => setHooks(hooks.filter((_, j) => j !== i))}
                  >
                    <X size={16} />
                    Remove Hook
                  </button>
                </fieldset>
              ))}
              <div>
                <button
                  type="button"
                  onClick={() =>
                    setHooks([
                      ...hooks,
                      {
                        name: "hook-" + (hooks.length + 1),
                        phase: "pre",
                        command: "",
                        args: "",
                        timeout: 300,
                        onFailure: "fail",
                      },
                    ])
                  }
                >
                  <Plus size={16} />
                  Add Hook
                </button>
              </div>
              <Variables
                label="Variables for hooks and commands"
                hint="Such as database passwords. Values are encrypted, never shown again, kept from restic and replaced with [redacted] in output."
                rows={rows}
                onChange={setRows}
              />
            </div>
          </section>
          <section
            className="rpanel form-section"
            id="policy-review"
            aria-labelledby="policy-review-title"
          >
            <header>
              <h2 id="policy-review-title">Review</h2>
            </header>
            <div className="rpanel-body">
              <Facts
                items={[
                  [
                    "Server",
                    servers.find((x) => x.id === server)?.name ??
                      "Choose a Server",
                  ],
                  [
                    "Sources",
                    sources.map((x) => x.name || "unnamed").join(", "),
                  ],
                  [
                    "Destinations",
                    destinations
                      .map(
                        (id, i) =>
                          `${i + 1}. ${repositories.find((r) => r.id === id)?.name ?? id}`,
                      )
                      .join(", ") || "None: add at least one",
                  ],
                  [
                    "Schedule",
                    schedule
                      ? `${schedule} (${timezone})`
                      : "Manual and Procedures only",
                  ],
                  [
                    "Retention",
                    kept.length
                      ? kept
                          .map(
                            ([k, label]) =>
                              `${retention[k]} ${label.toLowerCase()}`,
                          )
                          .join(", ") + (retention.prune ? ", then prune" : "")
                      : "Keeps every snapshot",
                  ],
                  [
                    "Hooks",
                    hooks.length
                      ? hooks.map((h) => `${h.name} (${h.phase})`).join(", ")
                      : "None",
                  ],
                  [
                    "Interrupted runs",
                    recover
                      ? `${attempts} more attempts, waiting ${waitMinutes} minutes each`
                      : "Fail",
                  ],
                ]}
              />
              {lockedDestinations.length > 0 && kept.length > 0 && (
                <p className="notice" role="note">
                  Retention does not forget or prune in append-only or
                  object-locked repositories; those keep every snapshot.
                </p>
              )}
              <p className="panel-text">
                Saving changes the policy only. Its next run uses this
                configuration; nothing is backed up or forgotten now.
              </p>
              <div className="retention-preview">
                {policy ? (
                  <button
                    type="button"
                    disabled={previewing}
                    onClick={() => void previewRetention()}
                  >
                    {previewing
                      ? "Asking the Server…"
                      : "Preview Retention Now"}
                  </button>
                ) : (
                  <p className="muted small">
                    Retention can be previewed once the policy has been saved
                    and has snapshots.
                  </p>
                )}
                {previewError && (
                  <p className="inline-error" role="alert">
                    {previewError}
                  </p>
                )}
                {preview && (
                  <ul className="copy-list" aria-label="Retention preview">
                    {preview.destinations.map((d) => (
                      <li key={d.id}>
                        <strong>{d.name}</strong>
                        {d.error ? (
                          <Status tone="bad">{d.error}</Status>
                        ) : d.reason ? (
                          <Status tone="neutral">{d.reason}</Status>
                        ) : (
                          <>
                            <Status tone={d.remove.length ? "warn" : "good"}>
                              Keeps {d.keep.length}
                              {d.keep.some((k) => k.held) &&
                                ` (${d.keep.filter((k) => k.held).length} held)`}
                              , would forget {d.remove.length}
                            </Status>
                            {d.remove.length > 0 && (
                              <small>
                                Forgets snapshots from{" "}
                                {d.remove
                                  .map((r) => new Date(r.time).toLocaleString())
                                  .slice(0, 5)
                                  .join(", ")}
                                {d.remove.length > 5 &&
                                  ` and ${d.remove.length - 5} more`}
                                .{" "}
                                {preview.prune
                                  ? "Their data is pruned in the same run."
                                  : "Their data stays in the repository until a prune."}
                              </small>
                            )}
                          </>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
          </section>
          <div className="form-actions sticky-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy || !server || destinations.length === 0}
            >
              {busy ? "Saving…" : "Save Policy"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

function Runs({
  policy,
  onClose,
  onOutput,
}: {
  policy: Policy;
  onClose: () => void;
  onOutput: (job: string) => void;
}) {
  const [runs, setRuns] = useState<Run[] | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<Policy & { runs: Run[] }>(`/backup-policies/${policy.id}`)
      .then((p) => setRuns(p.runs))
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [policy.id]);
  // New runs appear and unfinished ones follow their executions.
  useLive(
    [
      `api:/backup-policies/${policy.id}`,
      ...(runs ?? [])
        .filter((r) => r.jobId && !tones[r.status])
        .map((r) => `job:${r.jobId}`),
    ],
    load,
  );
  return (
    <Modal title={"History of " + policy.name} onClose={onClose} wide>
      <ErrorBox error={error} />
      {runs?.length === 0 && <p className="muted">No runs yet.</p>}
      {runs && runs.length > 0 && (
        <TableWrap>
          <table aria-label="Runs">
            <thead>
              <tr>
                <th>STARTED</th>
                <th>OUTCOME</th>
                <th>REPOSITORIES</th>
                <th>OUTPUT</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => (
                <tr key={r.id}>
                  <td>
                    {new Date(r.startedAt).toLocaleString()}
                    <small>
                      {r.trigger === "manual" ? "Manual" : "Procedure"}
                    </small>
                  </td>
                  <td>
                    <Badge tone={tones[r.status] ?? "neutral"}>
                      {r.status}
                    </Badge>
                    <AgentOptionHint
                      text={r.error}
                      server={policy.environmentId}
                      serverName={policy.server}
                    />
                    {r.added.length > 0 && (
                      <small>New volumes: {r.added.join(", ")}</small>
                    )}
                    {r.removed.length > 0 && (
                      <small>Volumes gone: {r.removed.join(", ")}</small>
                    )}
                  </td>
                  <td>
                    {r.result?.destinations.map((d) => (
                      <small key={d.name}>
                        {d.name}: {d.status},{" "}
                        {size(
                          d.snapshots.reduce((n, s) => n + s.bytesAdded, 0),
                        )}{" "}
                        added
                        {d.retention?.status === "applied" &&
                          ", kept " +
                            d.retention.kept +
                            ", forgot " +
                            d.retention.forgotten.length}
                        {d.retention?.status === "skipped" &&
                          ", retention skipped"}
                        {d.retention?.status === "failed" &&
                          ", retention failed: " + d.retention.error}
                      </small>
                    ))}
                  </td>
                  <td>
                    {r.jobId && (
                      <button onClick={() => onOutput(r.jobId)}>Output</button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Modal>
  );
}

// Policies lists backup policies and runs them.
export default function Policies({
  environments,
  onRepositories,
}: {
  environments: Environment[];
  onRepositories: () => void;
}) {
  const [policies, setPolicies] = useState<Policy[] | null>(null),
    [repositories, setRepositories] = useState<Repository[]>([]),
    [editing, setEditing] = useState<Policy | null | undefined>(undefined),
    [history, setHistory] = useState<Policy | null>(null),
    [pinging, setPinging] = useState<Policy | null>(null),
    [remove, setRemove] = useState<Policy | null>(null),
    [job, setJob] = useState(""),
    [warnings, setWarnings] = useState<string[]>([]),
    [error, setError] = useState("");
  const servers = environments.filter(
    (e) => e.kind === "docker" && e.endpoint.startsWith("agent://"),
  );
  async function load() {
    try {
      const [p, r] = await Promise.all([
        api<Policy[]>("/backup-policies"),
        api<Repository[]>("/backup-repositories"),
      ]);
      setPolicies(p);
      setRepositories(r);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function run(p: Policy) {
    try {
      setJob((await api<Job>(`/backup-policies/${p.id}/run`, "POST")).id);
    } catch (e) {
      setError(message(e));
    }
  }
  if (editing !== undefined)
    return (
      <Editor
        policy={editing}
        servers={servers}
        repositories={repositories}
        onClose={() => setEditing(undefined)}
        onSaved={(w) => {
          setEditing(undefined);
          setWarnings(w);
          void load();
        }}
      />
    );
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
        <span className="muted">
          Files, Docker volumes and database dumps on your Servers, backed up
          with restic: deduplicated, incremental and encrypted on the Server.
        </span>
        <button
          className="primary"
          disabled={servers.length === 0 || repositories.length === 0}
          onClick={() => setEditing(null)}
        >
          <Plus size={17} />
          New Policy
        </button>
      </div>
      <ErrorBox error={error} />
      {warnings.length > 0 && (
        <div className="notice" role="status">
          {warnings.map((w) => (
            <p key={w}>{w}</p>
          ))}
        </div>
      )}
      {policies?.length === 0 && (
        <Empty
          title="No Backup Policies Yet"
          action={
            repositories.length === 0 ? (
              <button onClick={onRepositories}>Add a Repository</button>
            ) : servers.length > 0 ? (
              <button type="button" onClick={() => setEditing(null)}>
                New Policy
              </button>
            ) : undefined
          }
        >
          {servers.length === 0
            ? "Backup policies run on Servers with the WeManageIt agent. Connect one and start its agent with -backups."
            : repositories.length === 0
              ? "Add a repository to save to, then create a policy for a Server."
              : "Create a policy to back up a Server's files, volumes and databases."}
        </Empty>
      )}
      {policies && policies.length > 0 && (
        <TableWrap>
          <table aria-label="Backup policies">
            <thead>
              <tr>
                <th>POLICY</th>
                <th>SOURCES</th>
                <th>REPOSITORIES</th>
                <th>SCHEDULE</th>
                <th>LAST RUN</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {policies.map((p) => (
                <tr key={p.id}>
                  <td>
                    <strong>{p.name}</strong>
                    <small>{p.server}</small>
                    {!p.enabled && <Badge>Disabled</Badge>}
                  </td>
                  <td>
                    {p.sources.map((s) => (
                      <small key={s.name}>
                        <span className="mono">{s.name}</span>: {describe(s)}
                      </small>
                    ))}
                  </td>
                  <td>{p.destinations.map((d) => d.name).join(" → ")}</td>
                  <td>
                    {p.schedule ? (
                      <>
                        <span className="mono">{p.schedule}</span>
                        <small>
                          {p.nextRun
                            ? "Next " + new Date(p.nextRun).toLocaleString()
                            : "Paused"}
                        </small>
                      </>
                    ) : (
                      <small className="muted">Manual</small>
                    )}
                  </td>
                  <td>
                    {p.lastRun ? (
                      <>
                        <Badge tone={tones[p.lastRun.status] ?? "neutral"}>
                          {p.lastRun.status}
                        </Badge>
                        <small>
                          {new Date(p.lastRun.startedAt).toLocaleString()}
                        </small>
                      </>
                    ) : (
                      <small className="muted">Never</small>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        className="icon-button"
                        aria-label={"Back up " + p.name + " now"}
                        title="Back up now"
                        onClick={() => void run(p)}
                      >
                        <Play size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"History of " + p.name}
                        title="History"
                        onClick={() => setHistory(p)}
                      >
                        <History size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Health check of " + p.name}
                        title="Health check pings"
                        onClick={() => setPinging(p)}
                      >
                        <HeartPulse size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Edit " + p.name}
                        title="Edit"
                        onClick={() => setEditing(p)}
                      >
                        <Pencil size={16} />
                      </button>
                      <button
                        className="icon-button destructive"
                        aria-label={"Delete " + p.name}
                        title="Delete"
                        onClick={() => setRemove(p)}
                      >
                        <Trash2 size={16} />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {pinging && (
        <HealthcheckDialog
          policy={pinging}
          onClose={() => {
            setPinging(null);
            void load();
          }}
        />
      )}
      {history && (
        <Runs
          policy={history}
          onClose={() => setHistory(null)}
          onOutput={(id) => {
            setHistory(null);
            setJob(id);
          }}
        />
      )}
      {remove && (
        <Modal title="Delete Backup Policy?" onClose={() => setRemove(null)}>
          <p>
            <strong>{remove.name}</strong>, its history and its schedule are
            deleted. Its snapshots stay in the repositories.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/backup-policies/${remove.id}`, "DELETE")
                  .then(() => {
                    setRemove(null);
                    void load();
                  })
                  .catch((e) => setError(message(e)))
              }
            >
              Delete Policy
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
