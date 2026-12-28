// Relocate Stack moves a Stack that runs in another tool's directory into
// its Server's projects directory: a preview of what stops, moves and
// stays, then an execution. The directory it left is kept until someone
// removes it here, by typing its path.
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { FolderInput } from "lucide-react";
import {
  api,
  message,
  type Environment,
  type RelocatePreview,
  type Stack,
} from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ImpactGate } from "../../components/ImpactSummary";
import { ChangeGateNotice } from "../changes/Gate";
import { JobDialog, type Job } from "../jobs/Executions";
import { follow } from "./BulkStacks";
import {
  OUTCOME_LABELS,
  lastLine,
  refused,
  runLimited,
  type Outcome,
} from "./bulk";
import { downtime, relocatableServers, sizeText } from "./relocation";

const plural = (n: number, one: string, many = one + "s") =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

function Mounts({
  title,
  list,
}: {
  title: string;
  list: RelocatePreview["moves"];
}) {
  if (list.length === 0) return null;
  return (
    <>
      <h3>{title}</h3>
      <ul>
        {list.map((m) => (
          <li key={m.kind + m.source}>
            <code>{m.source}</code>
            {m.kind === "volume" && " (named volume)"}
            {m.services.length > 0 && " · " + m.services.join(", ")}
          </li>
        ))}
      </ul>
    </>
  );
}

/** RelocatePlan shows what a move does, blockers first. */
export function RelocatePlan({ plan }: { plan: RelocatePreview }) {
  const stopping = plan.containers.filter((c) => c.running);
  return (
    <>
      {plan.blockers.length > 0 && (
        <div className="error" role="alert">
          <p>This Stack cannot be moved yet:</p>
          <ul>
            {plan.blockers.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
        </div>
      )}
      {plan.warnings.map((w) => (
        <p className="notice" key={w}>
          {w}.
        </p>
      ))}
      <dl className="facts">
        <div>
          <dt>From</dt>
          <dd>
            <code>{plan.source}</code>
          </dd>
        </div>
        {plan.destination && (
          <div>
            <dt>To</dt>
            <dd>
              <code>{plan.destination}</code>
            </dd>
          </div>
        )}
        <div>
          <dt>Data to Copy</dt>
          <dd>
            {sizeText(plan.sizeBytes)} in {plural(plan.files, "file")}
          </dd>
        </div>
        <div>
          <dt>Free Space</dt>
          <dd>{plan.freeBytes < 0 ? "Unknown" : sizeText(plan.freeBytes)}</dd>
        </div>
        <div>
          <dt>Expected Downtime</dt>
          <dd>{downtime(plan)}</dd>
        </div>
        <div>
          <dt>Containers That Stop</dt>
          <dd>
            {stopping.length === 0
              ? "None"
              : stopping.map((c) => c.name).join(", ")}
          </dd>
        </div>
      </dl>
      <Mounts title="Moves with the Directory" list={plan.moves} />
      <Mounts title="Stays Where It Is" list={plan.stays} />
    </>
  );
}

type Options = { checksums: boolean; keepStopped: boolean };

function RelocateOptions({
  value,
  onChange,
  disabled,
}: {
  value: Options;
  onChange: (v: Options) => void;
  disabled?: boolean;
}) {
  return (
    <>
      <label className="check">
        <input
          type="checkbox"
          checked={value.checksums}
          disabled={disabled}
          onChange={(e) => onChange({ ...value, checksums: e.target.checked })}
        />
        Verify with Checksums
      </label>
      <HelpTip doc="stacks" className="muted small">
        Compares every file&apos;s content after the copy, not only its size.
        The Stack stays down longer.
      </HelpTip>
      <label className="check">
        <input
          type="checkbox"
          checked={value.keepStopped}
          disabled={disabled}
          onChange={(e) =>
            onChange({ ...value, keepStopped: e.target.checked })
          }
        />
        Keep the Stack Stopped After the Move
      </label>
    </>
  );
}

const none: Options = { checksums: false, keepStopped: false };

/** RelocateDialog previews one Stack's move and queues it. */
export default function RelocateDialog({
  stack,
  onClose,
  onQueued,
}: {
  stack: Stack;
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const [plan, setPlan] = useState<RelocatePreview | null>(null),
    [options, setOptions] = useState(none),
    [ready, setReady] = useState(true),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function preview() {
    setError("");
    setPlan(null);
    try {
      setPlan(
        await api<RelocatePreview>(
          `/stacks/${stack.id}/relocate/preview`,
          "POST",
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void preview();
  }, [stack.id]);
  async function start() {
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(`/stacks/${stack.id}/relocate`, "POST", {
        version: stack.version,
        ...options,
      });
      onQueued(job.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const possible = !!plan && plan.blockers.length === 0;
  return (
    <Modal
      medium
      title={`Relocate ${stack.name}`}
      onClose={() => !busy && onClose()}
    >
      <p>
        Moves this Stack out of another tool&apos;s directory into
        WeManageIt&apos;s own. If anything fails, it starts again from the old
        directory, which is kept either way.
      </p>
      <ErrorBox error={error} />
      {!plan && !error && (
        <LoadingPlaceholder label="Reading the directory…" kind="card" inset />
      )}
      {plan && <RelocatePlan plan={plan} />}
      {possible && (
        <>
          <RelocateOptions
            value={options}
            onChange={setOptions}
            disabled={busy}
          />
          <ImpactGate
            route={{ method: "POST", path: `/api/stacks/${stack.id}/relocate` }}
            name={stack.name}
            onReady={setReady}
          />
          <ChangeGateNotice kind="compose.relocate" stacks={[stack.id]} />
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        {!possible && (plan || error) && (
          <button type="button" onClick={() => void preview()}>
            Check Again
          </button>
        )}
        <button
          type="button"
          className="primary"
          disabled={!possible || busy || !ready}
          onClick={() => void start()}
        >
          Relocate Stack
        </button>
      </div>
    </Modal>
  );
}

/** RelocateRow is Relocate Stack under a Stack in the Compose Stacks list,
 * where it applies, with why its Server cannot be used now. */
export function RelocateRow({
  stack,
  blocked,
  disabled,
  onRelocate,
}: {
  stack: Stack;
  blocked: string;
  disabled?: boolean;
  onRelocate: (stack: Stack) => void;
}) {
  if (!stack.relocatable) return null;
  const why = "relocate-blocked-" + stack.id;
  return (
    <p className="stack-row-action">
      <button
        type="button"
        className="text-button"
        aria-label={`Relocate ${stack.name}…`}
        aria-describedby={blocked ? why : undefined}
        disabled={disabled || !!blocked}
        onClick={() => onRelocate(stack)}
      >
        <FolderInput size={14} aria-hidden="true" />
        Relocate…
      </button>
      {blocked && <small id={why}>{blocked}</small>}
    </p>
  );
}

/** KeptDirectories says which old directories a moved Stack left. */
export function KeptDirectories({
  stack,
  disabled,
  onRemove,
}: {
  stack: Stack;
  disabled?: boolean;
  onRemove: (path: string) => void;
}) {
  return (
    <>
      {(stack.keptDirectories ?? []).map((k) => (
        <p className="notice" key={k.path}>
          Old directory kept at <code>{k.path}</code>{" "}
          <button
            type="button"
            className="text-button"
            disabled={disabled}
            onClick={() => onRemove(k.path)}
          >
            Remove Old Directory…
          </button>
        </p>
      ))}
    </>
  );
}

/** RemoveOldDirectory deletes one, once its path is typed. */
export function RemoveOldDirectory({
  stack,
  path,
  onClose,
  onQueued,
}: {
  stack: Stack;
  path: string;
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const [typed, setTyped] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function remove(e: FormEvent) {
    e.preventDefault();
    if (typed.trim() !== path) return;
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(
        `/stacks/${stack.id}/relocate/old-directory`,
        "DELETE",
        { path },
      );
      onQueued(job.id);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title="Remove Old Directory?"
      role="alertdialog"
      onClose={() => !busy && onClose()}
    >
      <form onSubmit={remove}>
        <p>
          This permanently deletes <code>{path}</code> and everything in it on
          the Server. It cannot be undone. {stack.name} keeps running from its
          new directory.
        </p>
        <ErrorBox error={error} />
        <Field label="Type the directory's path to confirm">
          <input
            value={typed}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="danger" disabled={busy || typed.trim() !== path}>
            Remove Old Directory
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Planned = { plan?: RelocatePreview; error?: string };

/** RelocateStacks moves a Server's Stacks out of other tools' directories,
 * one after another. */
export function RelocateStacks({
  stacks,
  environments,
  initial,
  blockedOn = () => "",
  onClose,
  onDone,
}: {
  stacks: Stack[];
  environments: Environment[];
  // initial is the Server to open with, when it has Stacks to move.
  initial: string;
  // blockedOn says why a Server cannot be used now.
  blockedOn?: (server: string) => string;
  onClose: () => void;
  onDone: () => void;
}) {
  // Fixed when the dialog opens: Stacks leave the list as they move.
  const [servers] = useState(() => relocatableServers(stacks, environments));
  const [server, setServer] = useState(
      () => servers.find((s) => s.id === initial)?.id ?? servers[0]?.id ?? "",
    ),
    [plans, setPlans] = useState<Record<string, Planned>>({}),
    [skipped, setSkipped] = useState<string[]>([]),
    [options, setOptions] = useState(none),
    [outcomes, setOutcomes] = useState<Record<string, Outcome>>({}),
    [busy, setBusy] = useState(false),
    [started, setStarted] = useState(false),
    [job, setJob] = useState("");
  const stopping = useRef(false);
  const list = useMemo(
    () => servers.find((s) => s.id === server)?.stacks ?? [],
    [servers, server],
  );
  const blocked = blockedOn(server);
  useEffect(() => {
    // A move that runs keeps its previews when the connection changes.
    if (started) return;
    let current = true;
    setPlans({});
    if (blocked) {
      setPlans(Object.fromEntries(list.map((s) => [s.id, { error: blocked }])));
      return;
    }
    void runLimited(
      list,
      3,
      async (s) => {
        let planned: Planned;
        try {
          planned = {
            plan: await api<RelocatePreview>(
              `/stacks/${s.id}/relocate/preview`,
              "POST",
            ),
          };
        } catch (e) {
          planned = { error: message(e) };
        }
        if (current) setPlans((p) => ({ ...p, [s.id]: planned }));
      },
      () => !current,
    );
    return () => {
      current = false;
    };
  }, [list, blocked]);
  const movable = list.filter((s) => plans[s.id]?.plan?.blockers.length === 0);
  const chosen = movable.filter((s) => !skipped.includes(s.id));
  async function start() {
    stopping.current = false;
    setBusy(true);
    setStarted(true);
    const set = (s: Stack, over: Partial<Outcome>) =>
      setOutcomes((o) => ({
        ...o,
        [s.id]: {
          ...(o[s.id] ?? {
            id: s.id,
            name: s.name,
            state: "waiting" as const,
            message: "",
          }),
          ...over,
        },
      }));
    for (const s of chosen) set(s, {});
    // One at a time: copies share the Server's disk.
    await runLimited(
      chosen,
      1,
      async (s) => {
        set(s, { state: "running" });
        try {
          const queued = await api<Job>(`/stacks/${s.id}/relocate`, "POST", {
            version: s.version,
            ...options,
          });
          set(s, { job: queued.id });
          const end = await follow(queued.id);
          set(
            s,
            end.state === "succeeded"
              ? { state: "done", message: "Old directory kept" }
              : { state: "failed", message: lastLine(end.output) || end.state },
          );
        } catch (e) {
          set(s, {
            state: refused((e as { status?: number }).status)
              ? "skipped"
              : "failed",
            message: message(e),
          });
        }
      },
      () => stopping.current,
    );
    if (stopping.current)
      for (const s of chosen)
        setOutcomes((o) =>
          o[s.id]?.state === "waiting"
            ? {
                ...o,
                [s.id]: {
                  ...o[s.id],
                  state: "skipped",
                  message: "Not started",
                },
              }
            : o,
        );
    setBusy(false);
    onDone();
  }
  return (
    <Modal wide title="Relocate Stacks" onClose={onClose}>
      <p>
        Moves Stacks out of other tools&apos; directories into WeManageIt&apos;s
        own, one after another. Each Stack is down while its files are copied.
        Old directories are kept.
      </p>
      {servers.length === 0 ? (
        <p>Every Stack already runs from WeManageIt&apos;s own directory.</p>
      ) : (
        <>
          <Field label="Server">
            <select
              value={server}
              disabled={started}
              onChange={(e) => {
                setServer(e.target.value);
                setSkipped([]);
              }}
            >
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({s.stacks.length})
                </option>
              ))}
            </select>
          </Field>
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Stacks to relocate"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Stack</th>
                  <th scope="col">Directory</th>
                  <th scope="col">Data</th>
                  <th scope="col">Downtime</th>
                  <th scope="col">Outcome</th>
                </tr>
              </thead>
              <tbody>
                {list.map((s) => {
                  const { plan, error } = plans[s.id] ?? {};
                  const o = outcomes[s.id];
                  const can = plan?.blockers.length === 0;
                  const notes = plan
                    ? [...plan.blockers, ...plan.warnings]
                    : error
                      ? [error]
                      : [];
                  return (
                    <tr key={s.id}>
                      <td>
                        <label className="check">
                          <input
                            type="checkbox"
                            checked={can && !skipped.includes(s.id)}
                            disabled={!can || started}
                            onChange={(e) =>
                              setSkipped((l) =>
                                e.target.checked
                                  ? l.filter((x) => x !== s.id)
                                  : [...l, s.id],
                              )
                            }
                          />
                          {s.name}
                        </label>
                      </td>
                      <td>
                        <code>{s.configuration.workingDirectory}</code>
                      </td>
                      <td>{plan && can ? sizeText(plan.sizeBytes) : "—"}</td>
                      <td>{plan && can ? downtime(plan) : "—"}</td>
                      <td>
                        {o
                          ? OUTCOME_LABELS[o.state]
                          : can
                            ? "Ready"
                            : plan || error
                              ? "Cannot be moved yet"
                              : "Checking…"}
                        {(o?.message ? [o.message] : o ? [] : notes).map(
                          (n) => (
                            <small className="row-detail" key={n}>
                              {n}
                            </small>
                          ),
                        )}
                        {o?.job && (
                          <button
                            type="button"
                            className="text-button"
                            aria-label={`Open the execution of ${s.name}`}
                            onClick={() => setJob(o.job!)}
                          >
                            Open Execution
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          <RelocateOptions
            value={options}
            onChange={setOptions}
            disabled={started}
          />
          {!started && chosen.length > 0 && (
            <ChangeGateNotice
              kind="compose.relocate"
              stacks={chosen.map((s) => s.id)}
            />
          )}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {started ? "Close" : "Cancel"}
        </button>
        {busy && chosen.length > 1 && (
          <button type="button" onClick={() => (stopping.current = true)}>
            Stop After This Stack
          </button>
        )}
        {!started && servers.length > 0 && (
          <button
            type="button"
            className="primary"
            disabled={chosen.length === 0}
            onClick={() => void start()}
          >
            Relocate {plural(chosen.length, "Stack")}
          </button>
        )}
      </div>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </Modal>
  );
}
