import {
  Suspense,
  lazy,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import {
  CheckCircle2,
  LoaderCircle,
  Play,
  RefreshCw,
  Save,
  XCircle,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Ago, TabStrip, tabKeys } from "../../components/workspace";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";

import type { NodeSpec } from "../flows/builder/graph";
import { LineDiff } from "./LineDiff";
import { kindNames, type Detail, type SessionRun } from "./api";

const Builder = lazy(() => import("../flows/builder/Builder"));

const active = (r?: SessionRun) =>
  !!r && ["queued", "running", "waiting"].includes(r.state);

function RunState({ run }: { run: SessionRun }) {
  const Icon = active(run)
    ? LoaderCircle
    : run.state === "succeeded"
      ? CheckCircle2
      : XCircle;
  return (
    <span
      className={
        "ais-state " +
        (active(run) ? "run" : run.state === "succeeded" ? "good" : "bad")
      }
    >
      <Icon
        size={15}
        aria-hidden="true"
        className={active(run) ? "spin" : undefined}
      />
      {run.state[0]?.toUpperCase() + run.state.slice(1)}
    </span>
  );
}

function RunResult({ run }: { run: SessionRun }) {
  return (
    <>
      {run.result !== undefined && run.result !== null && (
        <>
          <h4>Result</h4>
          <pre className="ais-out" tabIndex={0} aria-label="Result">
            {typeof run.result === "string"
              ? run.result
              : JSON.stringify(run.result, null, 2)}
          </pre>
        </>
      )}
      {run.output && (
        <>
          <h4>Output</h4>
          <pre className="ais-out" tabIndex={0} aria-label="Output">
            {run.output}
          </pre>
        </>
      )}
      {!run.output && (run.result === undefined || run.result === null) && (
        <p className="muted">{active(run) ? "Running…" : "No output."}</p>
      )}
    </>
  );
}

// Inputs asks for the JSON a script or Flow gets, and runs the draft.
function RunForm({
  session: s,
  onChanged,
}: {
  session: Detail;
  onChanged: (d: Detail) => void;
}) {
  const [text, setText] = useState(() =>
      JSON.stringify(s.draft.arguments ?? {}, null, 2),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    let args: unknown;
    try {
      args = JSON.parse(text || "{}");
      if (!args || typeof args !== "object" || Array.isArray(args))
        throw new Error();
    } catch {
      setError("Write the inputs as a JSON object");
      return;
    }
    setBusy(true);
    setError("");
    try {
      onChanged(
        await api<Detail>(`/ai-sessions/${s.id}/runs`, "POST", {
          arguments: args,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      className="ais-runform"
      onSubmit={(e) => {
        e.preventDefault();
        void run();
      }}
    >
      <Field
        label={s.kind === "flow" ? "Input (JSON)" : "Arguments (JSON)"}
        hint={
          s.kind === "flow"
            ? "Your own run does everything the Flow does, also the steps that change things."
            : "The draft runs as you, for at most five minutes."
        }
        keepHint
      >
        <textarea
          className="mono"
          rows={4}
          spellCheck={false}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} stay />
      <button disabled={busy || s.state === "working"}>
        <Play size={16} aria-hidden="true" /> Run Preview
      </button>
    </form>
  );
}

function FlowPicture({ session: s }: { session: Detail }) {
  const [list, setList] = useState<NodeSpec[]>([]);
  useEffect(() => {
    api<NodeSpec[]>("/flows/node-types")
      .then(setList)
      .catch(() => setList([]));
  }, []);
  const specs = useMemo(
    () => Object.fromEntries(list.map((x) => [x.type, x])),
    [list],
  );
  if (!s.draft.graph?.nodes.length)
    return <p className="muted">The Flow has no steps yet.</p>;
  return (
    <div className="ais-canvas">
      <Suspense fallback={<LoadingPlaceholder label="Loading the Flow…" />}>
        <Builder
          key={s.id}
          graph={s.draft.graph}
          specs={specs}
          specList={list}
          onChange={() => {}}
          selection={{ nodes: [], edges: [], notes: [], groups: [] }}
          onSelection={() => {}}
          readOnly
        />
      </Suspense>
    </div>
  );
}

function AppFrame({
  session: s,
  onChanged,
}: {
  session: Detail;
  onChanged: (d: Detail) => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const build = s.runs.find((r) => r.what === "build");
  const building = active(build);
  const go = async () => {
    setBusy(true);
    setError("");
    try {
      onChanged(
        await api<Detail>(`/ai-sessions/${s.id}/runs`, "POST", {
          arguments: {},
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <div className="ais-frame-bar">
        <span className="muted" role="status">
          {building
            ? "Building the preview…"
            : build && build.state !== "succeeded"
              ? "The last build failed. Its output is under Runs."
              : s.preview
                ? "Backends run as you."
                : "The app has no preview yet."}
        </span>
        {s.mayPreview && (
          <button
            type="button"
            disabled={busy || building || s.state === "working"}
            onClick={() => void go()}
          >
            <RefreshCw size={16} aria-hidden="true" />
            {s.preview ? "Build Again" : "Build Preview"}
          </button>
        )}
      </div>
      <ErrorBox error={error} stay />
      {s.preview && (
        <iframe
          key={s.preview}
          className="ais-app"
          title={"Preview of " + (s.draft.name || s.title)}
          src={s.preview + "&bare=1"}
        />
      )}
    </>
  );
}

function Preview({
  session: s,
  onChanged,
}: {
  session: Detail;
  onChanged: (d: Detail) => void;
}) {
  const run = s.runs.find((r) => r.what === s.kind);
  return (
    <div className="ais-preview">
      {!s.mayPreview && (
        <p className="notice">
          Preview jobs are turned off for AI Sessions in this workspace.
        </p>
      )}
      {s.kind === "app" ? (
        <AppFrame session={s} onChanged={onChanged} />
      ) : (
        <>
          {s.kind === "flow" ? (
            <FlowPicture session={s} />
          ) : (
            <pre className="ais-out" tabIndex={0} aria-label="Draft">
              {Object.values(s.draft.files ?? {})[0]}
            </pre>
          )}
          {s.mayPreview && (
            <RunForm key={s.id} session={s} onChanged={onChanged} />
          )}
          {run && (
            <section aria-label="Last run">
              <div className="ais-run-head">
                <h3>Last Run</h3>
                <RunState run={run} />
              </div>
              <RunResult run={run} />
            </section>
          )}
        </>
      )}
    </div>
  );
}

export function Changes({ session: s }: { session: Detail }) {
  if (!s.changes.length)
    return (
      <p className="muted ais-pad">
        {s.itemId
          ? "The draft is the same as the saved version."
          : "Nothing was changed yet."}
      </p>
    );
  return (
    <div className="ais-preview">
      {s.changes.map((c) => (
        <section key={c.path} aria-label={"Changes to " + c.path}>
          <h3 className="ais-path">
            {c.path}
            {c.kind !== "changed" && (
              <span className="tag">
                {c.kind === "added" ? "Added" : "Removed"}
              </span>
            )}
          </h3>
          <LineDiff
            before={c.before}
            after={c.after}
            label={`${c.path}, compared with the saved version`}
          />
        </section>
      ))}
    </div>
  );
}

function Runs({ session: s }: { session: Detail }) {
  if (!s.runs.length)
    return (
      <p className="muted ais-pad">
        Preview jobs the model and you start are listed here.
      </p>
    );
  return (
    <div className="ais-preview">
      {s.runs.map((r) => (
        <details key={r.jobId} className="ais-run">
          <summary>
            <span className="ais-run-name">{r.label}</span>
            <RunState run={r} />
            <span className="muted">
              {r.byAi ? "By AI" : "By you"}, <Ago at={r.createdAt} />
            </span>
          </summary>
          {r.arguments && Object.keys(r.arguments).length > 0 && (
            <>
              <h4>Arguments</h4>
              <pre className="ais-out" tabIndex={0} aria-label="Arguments">
                {JSON.stringify(r.arguments, null, 2)}
              </pre>
            </>
          )}
          <RunResult run={r} />
        </details>
      ))}
    </div>
  );
}

// SaveNew names an item that is saved for the first time.
function SaveNew({
  session: s,
  onClose,
  onSave,
}: {
  session: Detail;
  onClose: () => void;
  onSave: (name: string, path: string) => Promise<void>;
}) {
  const [name, setName] = useState(s.draft.name || s.title),
    [path, setPath] = useState(s.draft.path ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title={"Save " + kindNames[s.kind]} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          onSave(name, path)
            .then(onClose)
            .catch((x) => setError(message(x)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name">
          <input
            value={name}
            maxLength={80}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {s.kind === "app" && (
          <Field
            label="Path"
            hint="The app opens at /apps/ and this path. Empty makes one of the name."
            keepHint
          >
            <input
              value={path}
              spellCheck={false}
              onChange={(e) => setPath(e.target.value)}
            />
          </Field>
        )}
        <ErrorBox error={error} stay />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !name.trim()}>
            <Save size={16} aria-hidden="true" /> Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Tab = "preview" | "changes" | "runs";

// Result is the right side of a session: the draft at work, what changed
// and its preview jobs, with Save and Discard below.
export function Result({
  session: s,
  onChanged,
  open,
}: {
  session: Detail;
  onChanged: (d: Detail) => void;
  // open leads to the saved item.
  open?: ReactNode;
}) {
  const [tab, setTab] = useState<Tab>("preview"),
    [naming, setNaming] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const working = s.state === "working";
  const send = async (body: Record<string, unknown>) =>
    onChanged(await api<Detail>(`/ai-sessions/${s.id}/save`, "POST", body));
  async function act(work: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = () => {
    if (!s.itemId) return setNaming(true);
    return act(async () => {
      if (
        s.savedChange &&
        !(await confirmAction({
          title: `Save Over the Version of ${s.savedChange}?`,
          body: `${s.savedChange} saved this ${kindNames[s.kind].toLowerCase()} since the session began. Their version stays in the history.`,
          confirmLabel: "Save Over It",
        }))
      )
        return;
      await send(s.savedChange ? { replace: true } : {});
    });
  };
  const discard = () =>
    act(async () => {
      if (
        await confirmAction({
          title: "Discard the Draft?",
          body: "The draft goes back to the saved version. The conversation stays.",
          confirmLabel: "Discard Draft",
          danger: true,
        })
      )
        onChanged(await api<Detail>(`/ai-sessions/${s.id}/discard`, "POST"));
    });
  const tabs: [Tab, string, number?][] = [
    ["preview", "Preview"],
    ["changes", "Changes", s.changes.length],
    ["runs", "Runs", s.runs.length],
  ];
  return (
    <section className="ais-result" aria-label="Result">
      <TabStrip active={tab}>
        <div className="tab-list" role="tablist" aria-label="Result">
          {tabs.map(([id, label, n]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              tabIndex={tab === id ? 0 : -1}
              onKeyDown={tabKeys}
              onClick={() => setTab(id)}
            >
              {label}
              {!!n && <span className="tab-badge">{n}</span>}
            </button>
          ))}
        </div>
      </TabStrip>
      <div className="ais-body" role="tabpanel" aria-label={tab}>
        {tab === "preview" && <Preview session={s} onChanged={onChanged} />}
        {tab === "changes" && <Changes session={s} />}
        {tab === "runs" && <Runs session={s} />}
      </div>
      <footer className="ais-foot">
        <ErrorBox error={error} stay />
        <span className="muted">
          {s.savedChange
            ? `${s.savedChange} saved a newer version since this session began.`
            : s.state === "saved" && !s.changed
              ? `Saved as version ${s.baseVersion}.`
              : "Nothing is saved or deployed until you save it."}
        </span>
        {open}
        <button
          type="button"
          disabled={busy || working || !s.changed}
          onClick={() => void discard()}
        >
          Discard
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || working || (!s.changed && !!s.itemId)}
          onClick={() => void save()}
        >
          <Save size={16} aria-hidden="true" />
          {s.itemId ? "Save as New Version" : "Save " + kindNames[s.kind]}
        </button>
      </footer>
      {naming && (
        <SaveNew
          session={s}
          onClose={() => setNaming(false)}
          onSave={(name, path) => send({ name, ...(path ? { path } : {}) })}
        />
      )}
    </section>
  );
}
