// Business's Playbooks (#Business%20playbooks): steps that start when
// something happens to a customer. Each is a Flow that makes tasks in Work.
import { useEffect, useState } from "react";
import { Pencil, Play, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { issueHash, type Project } from "../work/model";
import type { RuleGraph } from "../work/rules";
import type { Playbook } from "./model";
import { EditDialog, NoRight, Text, changed, maxAge, useMe } from "./parts";
import {
  localDay,
  playbookEvents,
  playbookGraph,
  playbookLabel,
  readyPlaybooks,
  type PlaybookDraft,
} from "./sales";
import "./business.css";

export const usePlaybooks = (on = true) =>
  useList<{ playbooks: Playbook[] }>(on ? "/business/playbooks" : null, {
    maxAge,
    isEmpty: () => false,
  });

type Flow = {
  version: number;
  name: string;
  description: string;
  graph: RuleGraph;
};
type Task = {
  id: string;
  key: string;
  summary: string;
  parentId: string;
  assigneeName: string;
  statusCategory: string;
  dueDate: string | null;
};
type Tasks = { items: Task[]; total: number };

const search = (wql: string) =>
  "/work/search?" + new URLSearchParams({ wql, limit: "200" });

const blank: PlaybookDraft = {
  name: "",
  about: "",
  event: "business.customer.added",
  task: "{company}",
  steps: [{ summary: "", days: 1 }],
};

export default function BusinessPlaybooks() {
  const me = useMe(),
    may = !!me.data?.build,
    read = usePlaybooks(),
    [making, setMaking] = useState<PlaybookDraft | null>(null),
    [busy, setBusy] = useState(""),
    [error, setError] = useState("");
  if (me.data?.customers === "")
    return (
      <>
        <Title />
        <NoRight what="Playbooks" right="Read customers" />
      </>
    );
  const list = read.data?.playbooks ?? [],
    waiting = readyPlaybooks.filter(
      (r) => !list.some((p) => p.name === r.name),
    );
  const act = async (p: Playbook, what: "toggle" | "remove") => {
    setBusy(p.id);
    setError("");
    try {
      const f = await api<Flow>("/flows/" + p.id);
      if (what === "remove")
        await api("/flows/" + p.id, "DELETE", { version: f.version });
      else
        await api("/flows/" + p.id, "PUT", {
          name: f.name,
          description: f.description,
          kind: "graph",
          version: f.version,
          graph: {
            ...f.graph,
            nodes: f.graph.nodes.map((n) =>
              n.type === "trigger.wmi"
                ? {
                    ...n,
                    settings: { ...n.settings, disabled: !p.disabled },
                  }
                : n,
            ),
          },
        });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
      changed();
    }
  };
  return (
    <>
      <Title
        action={
          may && (
            <button
              type="button"
              className="primary"
              onClick={() => setMaking(blank)}
            >
              <Plus size={16} aria-hidden="true" />
              New Playbook
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {me.data?.work === false ? (
        <Empty title="Work Is Not Part of This Edition">
          Playbooks create tasks in Work.
        </Empty>
      ) : (
        <div className="bz-stack">
          <Running />
          <Panel title="All Playbooks">
            <ListState read={read} loading="Loading playbooks…" empty={null}>
              <ul className="bz-rows">
                {list.map((p) => (
                  <li key={p.id}>
                    <div>
                      <b>{p.name}</b>
                      <small>
                        {p.description ||
                          p.events
                            .map((e) => playbookEvents[e] ?? e)
                            .join(", ")}
                      </small>
                    </div>
                    <Status tone={p.disabled ? "neutral" : "good"}>
                      {p.disabled ? "Off" : "On"}
                    </Status>
                    {may && (
                      <>
                        <button
                          type="button"
                          disabled={busy === p.id}
                          aria-label={`Turn ${p.disabled ? "On" : "Off"} ${p.name}`}
                          onClick={() => void act(p, "toggle")}
                        >
                          {p.disabled ? "Turn On" : "Turn Off"}
                        </button>
                        <RowMenu
                          label={"More actions for " + p.name}
                          actions={[
                            {
                              label: "Edit in Flows",
                              icon: Pencil,
                              onSelect: () =>
                                (location.hash =
                                  "#Flows?flow=" + encodeURIComponent(p.id)),
                            },
                            {
                              label: "Remove Playbook",
                              icon: Trash2,
                              danger: true,
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: `Remove ${p.name}?`,
                                    body: "Its Flow goes to the trash. Tasks it created stay in Work.",
                                    confirmLabel: "Remove Playbook",
                                    danger: true,
                                  })
                                )
                                  void act(p, "remove");
                              },
                            },
                          ]}
                        />
                      </>
                    )}
                  </li>
                ))}
                {waiting.map((p) => (
                  <li key={p.name}>
                    <div>
                      <b>{p.name}</b>
                      <small>{p.about}</small>
                    </div>
                    <Status tone="neutral">Off</Status>
                    {may && (
                      <button
                        type="button"
                        aria-label={"Turn On " + p.name}
                        onClick={() => setMaking(p)}
                      >
                        Turn On
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </ListState>
            {me.data && !may && (
              <p className="muted small">
                Only administrators turn playbooks on, because they are Flows.
              </p>
            )}
          </Panel>
        </div>
      )}
      {making && <MakeDialog start={making} onClose={() => setMaking(null)} />}
    </>
  );
}

const Title = ({ action }: { action?: React.ReactNode }) => (
  <SectionTitle
    helpDoc="business"
    eyebrow="BUSINESS"
    title="Playbooks"
    description="Steps that start by themselves when something happens to a customer. Each one is a Flow."
    action={action}
  />
);

/** Running lists the playbooks whose tasks are not all done. */
function Running() {
  const open = useList<Tasks>(
      search(
        `labels = ${playbookLabel} AND parent IS EMPTY AND statusCategory != Done ORDER BY due`,
      ),
      { maxAge, isEmpty: (d) => d.items.length === 0 },
    ),
    keys = open.data?.items.map((t) => t.key) ?? [];
  const steps = useList<Tasks>(
    keys.length
      ? search(`parent IN (${keys.join(", ")}) ORDER BY due, created`)
      : null,
    { maxAge, isEmpty: () => false },
  );
  const today = localDay(new Date());
  return (
    <Panel title="Running Now">
      <ListState
        read={open}
        loading="Loading tasks…"
        empty={<p className="muted">No playbook is running.</p>}
      >
        <ul className="bz-rows">
          {open.data?.items.map((t) => {
            const all = steps.data?.items.filter((s) => s.parentId === t.id),
              done = all?.filter((s) => s.statusCategory === "done").length,
              next = all?.find((s) => s.statusCategory !== "done"),
              due = (next ?? t).dueDate;
            return (
              <li key={t.id}>
                <div>
                  <b>{t.summary}</b>
                  <small>
                    {next
                      ? `Step ${done! + 1} of ${all!.length}: ${next.summary}`
                      : all?.length
                        ? "Every step is done"
                        : t.assigneeName || "Nobody"}
                  </small>
                </div>
                {due && (
                  <Status tone={due < today ? "bad" : "neutral"}>
                    {due < today
                      ? "Overdue"
                      : "Due " +
                        formatDate(due + "T00:00:00Z", { timeZone: "UTC" })}
                  </Status>
                )}
                <a href={issueHash(t.key)} aria-label={"Open " + t.summary}>
                  Open
                </a>
              </li>
            );
          })}
        </ul>
      </ListState>
    </Panel>
  );
}

/** useProjects are the Work projects someone may add tasks to. */
export function useProjects() {
  const [projects, setProjects] = useState<Project[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Project[]>("/work/projects")
      .then((all) =>
        setProjects(
          all.filter((p) => !p.archivedAt && p.can.includes("create")),
        ),
      )
      .catch((e) => setError(message(e)));
  }, []);
  return { projects, error };
}

export function ProjectField({
  projects,
  value,
  hint,
  by,
  onChange,
}: {
  projects: Project[] | null;
  value: string;
  hint?: string;
  /** by is what value holds. */
  by: "id" | "key";
  onChange: (value: string) => void;
}) {
  return (
    <Field label="Project in Work" required hint={hint}>
      <select required value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Choose one</option>
        {projects?.map((p) => (
          <option key={p.id} value={p[by]}>
            {p.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

function MakeDialog({
  start,
  onClose,
}: {
  start: PlaybookDraft;
  onClose: () => void;
}) {
  const { projects, error } = useProjects(),
    ready = start !== blank;
  return (
    <EditDialog
      title={ready ? "Turn On " + start.name : "New Playbook"}
      saveLabel={ready ? "Turn On" : "Create Playbook"}
      start={{ ...start, project: "" }}
      save={({ project, ...p }) =>
        api("/flows", "POST", {
          name: p.name,
          description: p.about,
          kind: "graph",
          graph: playbookGraph(p, project),
        })
      }
      onClose={onClose}
    >
      {(v, set) => {
        const step = (i: number, change: Partial<(typeof v.steps)[number]>) =>
          set({
            steps: v.steps.map((s, n) => (n === i ? { ...s, ...change } : s)),
          });
        return (
          <>
            <ErrorBox error={error} />
            {!ready && (
              <>
                <Text
                  label="Name"
                  required
                  value={v.name}
                  onChange={(name) => set({ name })}
                />
                <Field label="Starts When">
                  <select
                    value={v.event}
                    onChange={(e) => set({ event: e.target.value })}
                  >
                    {Object.entries(playbookEvents).map(([k, label]) => (
                      <option key={k} value={k}>
                        {label}
                      </option>
                    ))}
                  </select>
                </Field>
              </>
            )}
            <ProjectField
              projects={projects}
              by="key"
              value={v.project}
              hint="Its tasks go here, to whoever looks after the customer."
              onChange={(project) => set({ project })}
            />
            <Text
              label="Task"
              required
              value={v.task}
              onChange={(task) => set({ task })}
              hint="{company} becomes the customer's name, here and in the steps."
            />
            <fieldset className="bz-steps">
              <legend>Steps</legend>
              {v.steps.map((s, i) => (
                <div key={i}>
                  <input
                    aria-label={`Step ${i + 1}`}
                    required
                    maxLength={150}
                    value={s.summary}
                    onChange={(e) => step(i, { summary: e.target.value })}
                  />
                  <label>
                    Due in Days
                    <input
                      type="number"
                      min={0}
                      max={365}
                      required
                      value={s.days}
                      onChange={(e) =>
                        step(i, { days: Number(e.target.value) })
                      }
                    />
                  </label>
                  <button
                    type="button"
                    className="icon"
                    aria-label={`Remove step ${i + 1}`}
                    disabled={v.steps.length === 1}
                    onClick={() =>
                      set({ steps: v.steps.filter((_, n) => n !== i) })
                    }
                  >
                    <Trash2 size={16} aria-hidden="true" />
                  </button>
                </div>
              ))}
              {v.steps.length < 20 && (
                <button
                  type="button"
                  onClick={() =>
                    set({ steps: [...v.steps, { summary: "", days: 7 }] })
                  }
                >
                  <Plus size={16} aria-hidden="true" />
                  Add Step
                </button>
              )}
            </fieldset>
            <p className="muted small">
              It runs with your rights in Work. You can also start it from a
              customer&rsquo;s page.
            </p>
          </>
        );
      }}
    </EditDialog>
  );
}

/** StartPlaybook starts one for a customer. */
export function StartPlaybook({
  company,
  onClose,
  onDone,
}: {
  company: { id: string; name: string };
  onClose: () => void;
  onDone: (said: string) => void;
}) {
  const read = usePlaybooks(),
    list = read.data?.playbooks.filter((p) => p.byHand && !p.disabled) ?? [],
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title="Start Playbook" onClose={onClose} medium>
      <p>For {company.name}. Its tasks go to whoever looks after them.</p>
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading playbooks…" empty={null}>
        {!list.length ? (
          <p className="muted">
            No playbook is on. An administrator can turn one on under Playbooks.
          </p>
        ) : (
          <ul className="bz-rows">
            {list.map((p) => (
              <li key={p.id}>
                <div>
                  <b>{p.name}</b>
                  <small>{p.description}</small>
                </div>
                <button
                  type="button"
                  disabled={busy}
                  aria-label={"Start " + p.name}
                  onClick={async () => {
                    setBusy(true);
                    setError("");
                    try {
                      await api(
                        `/business/companies/${company.id}/playbooks/${p.id}`,
                        "POST",
                      );
                      onDone(`${p.name} started. Its tasks appear in Work.`);
                      onClose();
                    } catch (e) {
                      setError(message(e));
                      setBusy(false);
                    }
                  }}
                >
                  <Play size={16} aria-hidden="true" />
                  Start
                </button>
              </li>
            ))}
          </ul>
        )}
      </ListState>
    </Modal>
  );
}
