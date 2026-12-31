// CI Pipelines (#CI%20pipelines): the pipelines of every project the
// connected Git accounts can see, in one view (docs/CI-PIPELINES.md).
import { useEffect, useState } from "react";
import {
  Ban,
  Check,
  Hand,
  LoaderCircle,
  RotateCcw,
  Settings2,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate, formatTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { poll } from "../../lib/poll";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { MetricStrip, Panel } from "../../components/workspace";
import PipelineDialog from "./PipelineDialog";
import ProjectsDialog from "./ProjectsDialog";
import { StateText } from "./StateText";
import {
  bars,
  counts,
  matches,
  person,
  progress,
  progressText,
  providerName,
  sections,
  stateName,
  today,
  took,
  unfinished,
  type Act,
  type Layout,
  type Pipeline,
  type Preferences,
  type Project,
  type Show,
  type View,
} from "./model";
import "./cipipelines.css";

const small = {
  running: LoaderCircle,
  passed: Check,
  failed: X,
  waiting: Hand,
  canceled: Ban,
};

function Stages({ of }: { of: Pipeline }) {
  if (!of.stages?.length) return <span />;
  return (
    <ul className="ci-stages" aria-label="Stages">
      {of.stages.map((s) => {
        const Icon = small[s.state as keyof typeof small];
        return (
          <li key={s.name} className={s.state}>
            {Icon && <Icon size={13} aria-hidden="true" />}
            {s.name}
            <span className="sr-only">, {stateName[s.state]}</span>
          </li>
        );
      })}
    </ul>
  );
}

function Bar({ of }: { of: Pipeline }) {
  const at = progress(of);
  return at === null ? null : (
    <div
      className="ci-progress"
      role="img"
      aria-label={at + " percent of the usual time"}
    >
      <i style={{ width: at + "%" }} />
    </div>
  );
}

/** when says what the state alone does not: since when, or how long. */
function when(p: Pipeline) {
  if (p.state === "running") return progressText(p);
  const at = p.finishedAt && !unfinished(p) ? p.finishedAt : p.createdAt;
  const time = today(at)
    ? formatTime(at, { hour: "numeric", minute: "2-digit" })
    : formatDate(at);
  if (p.state === "queued") return "Since " + time;
  if (p.state === "waiting") return "Waiting since " + time;
  return time + (p.seconds ? " · took " + took(p.seconds) : "");
}

type Doing = {
  manage: boolean;
  busy: string;
  open: (p: Pipeline) => void;
  act: (p: Pipeline, what: Act) => void;
};

function Button({
  p,
  project,
  doing,
}: {
  p: Pipeline;
  project?: Project;
  doing: Doing;
}) {
  const name = `#${p.number}, ${project?.name ?? ""}`,
    busy = doing.busy === p.project + p.id;
  if (doing.manage && p.state === "failed")
    return (
      <button
        type="button"
        className="secondary"
        disabled={busy}
        aria-label={"Retry " + name}
        onClick={() => doing.act(p, "retry")}
      >
        <RotateCcw size={16} aria-hidden="true" /> Retry
      </button>
    );
  if (
    doing.manage &&
    project?.provider !== "gitea" &&
    (p.state === "running" || p.state === "queued")
  )
    return (
      <button
        type="button"
        className="secondary"
        disabled={busy}
        aria-label={"Cancel " + name}
        onClick={() => doing.act(p, "cancel")}
      >
        Cancel
      </button>
    );
  const label = p.state === "waiting" ? "Review" : "Details";
  return (
    <button
      type="button"
      className="secondary"
      aria-label={`${label} of ${name}`}
      onClick={() => doing.open(p)}
    >
      {label}
    </button>
  );
}

const about = (p: Pipeline) =>
  [p.title, p.workflow !== p.title && p.workflow].filter(Boolean).join(" · ");

function ByState({
  list,
  all,
  projects,
  doing,
}: {
  list: Pipeline[];
  all: Pipeline[];
  projects: Map<string, Project>;
  doing: Doing;
}) {
  return sections(list, all).map((s) => (
    <Panel
      key={s.title}
      title={s.title}
      flush
      meta={<span className="ci-count">{s.items.length}</span>}
    >
      <ul className="ci-rows">
        {s.items.map((p) => (
          <li key={p.project + p.id}>
            <div className="ci-what">
              <button
                type="button"
                className="ci-name"
                onClick={() => doing.open(p)}
              >
                {projects.get(p.project)?.name ?? "Project"}
              </button>
              {about(p) && <span>{about(p)}</span>}
              <span className="mono">
                {[p.ref, "#" + p.number, person(p.by)]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            </div>
            <Stages of={p} />
            <div className="ci-when">
              <StateText state={p.state} />
              <Bar of={p} />
              <span>{when(p)}</span>
            </div>
            <div className="ci-do">
              <Button p={p} project={projects.get(p.project)} doing={doing} />
            </div>
          </li>
        ))}
      </ul>
    </Panel>
  ));
}

function ByProject({
  list,
  all,
  projects,
  doing,
}: {
  list: Pipeline[];
  all: Pipeline[];
  projects: Project[];
  doing: Doing;
}) {
  // Projects where something happened last come first.
  const order = [...new Set(list.map((p) => p.project))];
  return (
    <div className="ci-cards">
      {order.map((key) => {
        const project = projects.find((p) => p.key === key);
        if (!project) return null;
        const own = all.filter((p) => p.project === key),
          shown = list.filter((p) => p.project === key),
          rows = shown.filter((p, i) => unfinished(p) || i < 3),
          history = bars(own),
          failed = history.filter((b) => b.state === "failed").length;
        return (
          <Panel
            key={key}
            title={project.name}
            meta={
              <span className="ci-count">{providerName(project.provider)}</span>
            }
          >
            <div
              className="ci-bars"
              role="img"
              aria-label={`Last ${history.length} pipelines of ${project.name}: ${failed} failed`}
            >
              {history.map((b) => (
                <i
                  key={b.id}
                  className={b.state}
                  title={b.label}
                  style={{ height: b.height + "%" }}
                />
              ))}
            </div>
            <p className="ci-caption">
              Last {history.length}{" "}
              {history.length === 1 ? "pipeline" : "pipelines"}, by duration
            </p>
            <ul className="ci-runs">
              {rows.map((p) => (
                <li key={p.id}>
                  <div>
                    <button
                      type="button"
                      className="ci-name mono"
                      onClick={() => doing.open(p)}
                    >
                      {p.ref || "#" + p.number}
                    </button>
                    <StateText state={p.state} />
                  </div>
                  <span>
                    {[about(p), person(p.by), when(p)]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                  <Bar of={p} />
                  <div>
                    <Stages of={p} />
                    <Button p={p} project={project} doing={doing} />
                  </div>
                </li>
              ))}
            </ul>
          </Panel>
        );
      })}
    </div>
  );
}

function Choice<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: [T, string][];
  onChange: (v: T) => void;
}) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map(([v, name]) => (
        <button
          key={v}
          type="button"
          aria-pressed={v === value}
          onClick={() => onChange(v)}
        >
          {name}
        </button>
      ))}
    </div>
  );
}

const done: Record<Act, string> = {
  retry: "is being tried again",
  cancel: "is being canceled",
  approve: "is approved",
};

export default function CIPipelines() {
  const [scope, setScope] = useState<"mine" | "all">("mine"),
    [show, setShow] = useState<Show>("all"),
    [q, setQ] = useState(""),
    [opened, setOpened] = useState<{ project: string; id: number } | null>(
      null,
    ),
    [choosing, setChoosing] = useState(false),
    // The layout just picked, until Core's answer has it.
    [picked, setPicked] = useState<Layout | null>(null),
    [busy, setBusy] = useState(""),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  const read = useList<View>(
    "/ci-pipelines" + (scope === "all" ? "?scope=all" : ""),
    { maxAge: 10_000, isEmpty: () => false, keep: "ci-pipelines" },
  );
  // The times on the page go on between two answers.
  const [, tick] = useState(0);
  useEffect(() => poll(() => tick((n) => n + 1), 15_000), []);
  const v = read.data;
  const all = (v?.pipelines ?? []).filter((p) => p.state !== "skipped");
  const projects = new Map((v?.projects ?? []).map((p) => [p.key, p]));
  const layout = picked ?? v?.preferences.layout ?? "state";
  const mine = v?.preferences.projects.length ?? 0;
  const list = all.filter(
    (p) =>
      (show === "all" ||
        (show === "unfinished" ? unfinished(p) : p.state === "failed")) &&
      matches(p, projects.get(p.project)?.name ?? "", q),
  );
  const n = counts(all);

  async function save(next: Preferences) {
    await api("/ci-pipelines/preferences", "PUT", next);
    await read.retry();
  }
  async function pick(next: Layout) {
    if (!v) return;
    setPicked(next);
    setError("");
    try {
      await save({ ...v.preferences, layout: next });
    } catch (e) {
      setError(message(e));
    }
  }
  /** act returns whether it was done. */
  async function act(p: Pipeline, what: Act, job = 0) {
    const name = `${projects.get(p.project)?.name ?? "Pipeline"} #${p.number}`;
    if (
      what === "cancel" &&
      !(await confirmAction({
        title: `Cancel Pipeline #${p.number}?`,
        body: `${projects.get(p.project)?.name}, ${p.ref}. Jobs that are running stop. You can retry it later.`,
        confirmLabel: "Cancel Pipeline",
        danger: true,
      }))
    )
      return false;
    setBusy(p.project + p.id);
    setNote("");
    setError("");
    try {
      await api("/ci-pipelines/" + what, "POST", {
        project: p.project,
        id: p.id,
        job,
      });
      setNote(job ? `A job of ${name} is starting.` : `${name} ${done[what]}.`);
      await read.retry();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy("");
    }
  }
  const doing: Doing = {
    manage: v?.manage ?? false,
    busy,
    open: (p) => {
      setError("");
      setOpened({ project: p.project, id: p.id });
    },
    act: (p, what) => void act(p, what),
  };
  const filtered = show !== "all" || q.trim() !== "";
  return (
    <>
      <SectionTitle
        helpDoc="ci-pipelines"
        eyebrow="AUTOMATION"
        title="CI Pipelines"
        description="Every pipeline of your connected Git accounts, live."
        action={
          !!v?.accounts && (
            <button
              type="button"
              className="secondary"
              onClick={() => setChoosing(true)}
            >
              <Settings2 size={18} aria-hidden="true" /> Choose Projects
            </button>
          )
        }
      />
      {note && (
        <div className="notice success" role="status">
          {note}
        </div>
      )}
      {!opened && <ErrorBox error={error} />}
      <ListState read={read} loading="Loading CI pipelines…" empty={null}>
        {v && !v.accounts ? (
          <Empty
            title="No Git Account Yet"
            action={
              <a className="button" href="#Git%20repositories">
                Connect a Git Account
              </a>
            }
          >
            Connect GitLab, GitHub, Gitea or Forgejo with an access token, and
            the pipelines of its projects show here.
          </Empty>
        ) : (
          v && (
            <>
              <MetricStrip
                label="Pipelines now"
                items={[
                  { label: "Running", value: n.running },
                  { label: "Queued", value: n.queued },
                  { label: "Need Approval", value: n.waiting },
                  { label: "Failed Today", value: n.failed },
                ]}
              />
              <div className="ci-bar">
                {mine > 0 && (
                  <Choice
                    label="Projects"
                    value={scope}
                    options={[
                      ["mine", `My Projects (${mine})`],
                      ["all", "All Projects"],
                    ]}
                    onChange={setScope}
                  />
                )}
                <Choice
                  label="State"
                  value={show}
                  options={[
                    ["all", "All"],
                    ["unfinished", "Unfinished"],
                    ["failed", "Failed"],
                  ]}
                  onChange={setShow}
                />
                <input
                  type="search"
                  aria-label="Search pipelines"
                  placeholder="Search branch, title or person"
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                />
                <Choice
                  label="Layout"
                  value={layout}
                  options={[
                    ["state", "By What Is Happening"],
                    ["project", "By Project"],
                  ]}
                  onChange={(l) => void pick(l)}
                />
              </div>
              {v.problems.length > 0 && (
                <div className="notice warning" role="status">
                  <ul className="ci-problems">
                    {v.problems.map((p) => (
                      <li key={p.name + p.message}>
                        <strong>{p.name}</strong>: {p.message}.
                      </li>
                    ))}
                  </ul>
                </div>
              )}
              {!list.length ? (
                <Empty
                  title={filtered ? "No Pipelines Match" : "No Pipelines Yet"}
                  action={
                    filtered ? (
                      <button
                        type="button"
                        className="secondary"
                        onClick={() => {
                          setShow("all");
                          setQ("");
                        }}
                      >
                        Clear Filters
                      </button>
                    ) : (
                      mine > 0 &&
                      scope === "mine" && (
                        <button
                          type="button"
                          className="secondary"
                          onClick={() => setScope("all")}
                        >
                          Show All Projects
                        </button>
                      )
                    )
                  }
                >
                  {filtered
                    ? "Show every state, or clear the search."
                    : "Pipelines show here as soon as one of these projects has some."}
                </Empty>
              ) : layout === "project" ? (
                <ByProject
                  list={list}
                  all={all}
                  projects={v.projects}
                  doing={doing}
                />
              ) : (
                <div className="ci-sections">
                  <ByState
                    list={list}
                    all={all}
                    projects={projects}
                    doing={doing}
                  />
                </div>
              )}
              {v.hidden > 0 && (
                <p className="muted">
                  These are the {v.projects.length} projects with the latest
                  activity. {v.hidden} more are left out: choose the ones you
                  want to see.
                </p>
              )}
            </>
          )
        )}
      </ListState>
      {choosing && v && (
        <ProjectsDialog
          preferences={{ ...v.preferences, layout }}
          onClose={() => setChoosing(false)}
          onSave={async (next) => {
            await save(next);
            setChoosing(false);
            setScope("mine");
            setNote(
              next.projects.length
                ? "Saved. This page opens with these projects."
                : "Saved. This page opens with all projects.",
            );
          }}
        />
      )}
      {opened && (
        <PipelineDialog
          project={projects.get(opened.project)}
          pipelineKey={opened}
          busy={busy !== ""}
          error={error}
          act={act}
          onClose={() => {
            setOpened(null);
            setError("");
          }}
        />
      )}
    </>
  );
}
