import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { ArrowDown, ArrowUp, Copy, Play, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { Markdown, parse } from "../wiki/markdown";
import type { Doc } from "../wiki/catalog";
import { RunRow, StartRun } from "./Panels";
import {
  compare,
  currentStep,
  inputsBefore,
  kindHints,
  kindLabels,
  linkLabels,
  makesChange,
  move,
  newStep,
  routeFromLocation,
  runHash,
  runTone,
  runWords,
  runbookHash,
  runsItem,
  stateWords,
  stepTone,
  summary,
  type Definition,
  type Link,
  type Route,
  type Run,
  type RunStep,
  type Runbook,
  type Step,
  type StepKind,
  type Version,
} from "./model";
import "./runbooks.css";
import { poll } from "../../lib/poll";
import { InTenant } from "../../lib/in-tenant";
import { HelpTip } from "../../components/HelpTip";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { routeEvent } from "../../lib/workroute";
import {
  NoneInWorkspace,
  WorkspaceScope,
  useWorkspace,
} from "../../components/WorkspaceScope";
import {
  areaById,
  areaIds,
  areaTitle,
  copiedIn,
  copyHash,
  withWorkspace,
  workspaceAreas,
  type WorkspaceArea,
} from "../../lib/workspaces";

/** MayWrite says the person may make Runbooks here. */
export const MayWrite = createContext(true);

/** A link's name; a workspace goes by its title. */
const linkName = (l: Link) =>
  l.kind === "workspace" ? areaTitle(areaById(l.ref)) : l.name || l.ref;

/** What a step can be inside a tenant (docs/RUNBOOKS.md). */
const tenantKinds: StepKind[] = ["instruction", "check", "input"];

function go(hash: string) {
  history.pushState(null, "", hash);
  dispatchEvent(new PopStateEvent("popstate"));
  window.scrollTo(0, 0);
}

// Step text is Markdown, read with the Wiki's reader: React elements only,
// so text can only ever be text. Links to other sites open in a new tab;
// relative links name nothing.
const stepDoc: Doc = {
  slug: "runbook",
  file: "RUNBOOK.md",
  path: "runbook/step.md",
  label: "Runbook",
  title: "Runbook",
  summary: "",
  section: "",
  markdown: "",
  pages: [],
};

function Text({ source }: { source?: string }) {
  const blocks = useMemo(() => parse(source ?? ""), [source]);
  if (!source?.trim()) return null;
  return (
    <div className="rb-markdown wiki-body">
      <Markdown blocks={blocks} ctx={{ doc: stepDoc }} />
    </div>
  );
}

/** The Runbooks page: the list, a Runbook (#runbook/<id>/<tab>) or a run
 * (#runbook-run/<number>), following the address as it changes. */
export default function Runbooks({
  workspace,
  area,
}: {
  /** The id of the Automation workspace whose Runbooks list. */
  workspace?: string;
  /** The workspace whose own tab this is; its Runbooks come first. */
  area?: WorkspaceArea;
}) {
  const list = area ? copyHash(area, "Runbooks") : "#Runbooks";
  const [route, setRoute] = useState<Route>(() => routeFromLocation());
  useEffect(() => {
    const update = () => setRoute(routeFromLocation());
    addEventListener("hashchange", update);
    addEventListener("popstate", update);
    addEventListener(routeEvent, update);
    return () => {
      removeEventListener("hashchange", update);
      removeEventListener("popstate", update);
      removeEventListener(routeEvent, update);
    };
  }, []);
  if (route.kind === "runbook")
    return (
      <RunbookPage key={route.id} id={route.id} tab={route.tab} list={list} />
    );
  if (route.kind === "run")
    return <RunPage key={route.number} number={route.number} list={list} />;
  return <RunbookList workspace={workspace} tab={route.tab} area={area} />;
}

function RunbookList({
  workspace,
  area,
  tab,
}: {
  workspace?: string;
  area?: WorkspaceArea;
  tab: "runbooks" | "runs";
}) {
  const view = useWorkspace(area, /^#Runbooks(\?|$)/);
  const [every, setItems] = useState<Runbook[] | null>(null),
    [everyRun, setRuns] = useState<Run[] | null>(null),
    [deleted, setDeleted] = useState(false),
    [error, setError] = useState(""),
    [creating, setCreating] = useState(false);
  const inTenant = useContext(InTenant);
  const mayWrite = useContext(MayWrite);
  const items =
    every && view.id
      ? every.filter((b) => b.workspaces?.includes(view.id))
      : every;
  // A run belongs where its Runbook does.
  const runs =
    everyRun && view.id
      ? everyRun.filter((r) => items?.some((b) => b.id === r.runbookId))
      : everyRun;
  const scope = workspace ? "workspace=" + workspace : "";
  const load = useCallback(async () => {
    try {
      const [b, r] = await Promise.all([
        api<Runbook[]>(`/runbooks?${scope}${deleted ? "&deleted=true" : ""}`),
        api<{ runs: Run[] }>(`/runbook-runs?${scope}`),
      ]);
      setItems(b);
      setRuns(r.runs);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [scope, deleted]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/runbooks", "api:/runbook-runs"], load);
  return (
    <>
      <SectionTitle
        helpDoc="runbooks"
        eyebrow="KNOW WHAT TO DO NEXT"
        title="Runbooks"
        description="Write down how your team handles a situation, step by step, and keep a record of every run."
        action={
          mayWrite ? (
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={18} />
              New Runbook
            </button>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {view.own && (
        <WorkspaceScope area={view.own} all={view.all} onChange={view.show} />
      )}
      <Tabs
        label="Runbooks"
        tabs={[
          { id: "runbooks", label: "Runbooks", badge: items?.length },
          {
            id: "runs",
            label: "Runs",
            badge:
              runs?.filter((r) => r.state === "running").length || undefined,
          },
        ]}
        active={tab}
        onChange={(t) =>
          go(
            withWorkspace(
              t === "runs" ? "#Runbooks?tab=runs" : "#Runbooks",
              view.id,
            ),
          )
        }
      >
        {tab === "runbooks" ? (
          <>
            <label className="rb-toggle">
              <input
                type="checkbox"
                checked={deleted}
                onChange={(e) => setDeleted(e.target.checked)}
              />{" "}
              Show deleted Runbooks
            </label>
            {items === null ? (
              <LoadingPlaceholder label="Loading Runbooks…" />
            ) : items.length === 0 && view.id && !deleted ? (
              <NoneInWorkspace of="Runbooks" view={view}>
                A Runbook shows here when it was written here, or when Applies
                To names this workspace or something of it.
              </NoneInWorkspace>
            ) : items.length === 0 ? (
              <Empty
                title={
                  deleted ? "No Deleted Runbooks" : "Write Your First Runbook"
                }
                action={
                  deleted || !mayWrite ? undefined : (
                    <button type="button" onClick={() => setCreating(true)}>
                      New Runbook
                    </button>
                  )
                }
              >
                {deleted
                  ? "Deleted Runbooks are kept here with their runs, ready to restore."
                  : "No Runbooks yet."}
              </Empty>
            ) : (
              <TableWrap label="Runbooks">
                <table className="rb-table">
                  <thead>
                    <tr>
                      <th>Name</th>
                      {!inTenant && <th>Applies To</th>}
                      <th>Version</th>
                      <th>Last Run</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((b) => (
                      <tr key={b.id}>
                        <td>
                          <a href={runbookHash(b.id)}>{b.name}</a>
                          {b.description && <small>{b.description}</small>}
                        </td>
                        {!inTenant && (
                          <td>
                            {b.links.length === 0
                              ? "Not linked"
                              : b.links.slice(0, 3).map(linkName).join(", ") +
                                (b.links.length > 3
                                  ? ` and ${b.links.length - 3} more`
                                  : "")}
                          </td>
                        )}
                        <td>
                          {b.published ? (
                            `Version ${b.published}`
                          ) : (
                            <Badge>Draft</Badge>
                          )}
                        </td>
                        <td>
                          {b.lastRun ? (
                            <a href={runHash(b.lastRun.number)}>
                              <Status tone={runTone(b.lastRun.state)}>
                                {runWords[b.lastRun.state]}
                              </Status>{" "}
                              <Ago at={b.lastRun.startedAt} />
                            </a>
                          ) : (
                            "Never run"
                          )}
                          {b.openRuns > 0 && (
                            <small>{b.openRuns} in progress</small>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </>
        ) : runs === null ? (
          <LoadingPlaceholder label="Loading runs…" />
        ) : runs.length === 0 && !!everyRun?.length ? (
          <NoneInWorkspace of="Runs" view={view}>
            No Runbook of this workspace has run.
          </NoneInWorkspace>
        ) : runs.length === 0 ? (
          <Empty title="No Runs Yet">
            {inTenant
              ? "Start a run from a Runbook."
              : "Start a run from a Runbook, an incident, a Server or a Stack."}
          </Empty>
        ) : (
          <ul className="inc-list rb-runs">
            {runs.map((r) => (
              <RunRow key={r.id} run={r} />
            ))}
          </ul>
        )}
      </Tabs>
      {creating && (
        <CreateRunbook
          workspace={workspace}
          area={area && areaIds[area]}
          onClose={() => setCreating(false)}
        />
      )}
    </>
  );
}

function CreateRunbook({
  workspace,
  area,
  onClose,
}: {
  workspace?: string;
  /** The id of the workspace it is written in: it is linked to it. */
  area?: string;
  onClose: () => void;
}) {
  const [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function create() {
    setBusy(true);
    try {
      const b = await api<Runbook>("/runbooks", "POST", {
        name,
        description,
        workspaceId: workspace ?? "",
        area,
      });
      onClose();
      go(runbookHash(b.id));
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="New Runbook" onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Name">
        <input
          value={name}
          maxLength={80}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <Field label="Description" hint="When to use it, in a sentence.">
        <textarea
          rows={2}
          value={description}
          maxLength={1000}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button disabled={busy} onClick={onClose}>
          Cancel
        </button>
        <button
          className="primary"
          disabled={busy || !name.trim()}
          onClick={() => void create()}
        >
          {busy ? "Creating…" : "Create Runbook"}
        </button>
      </div>
    </Modal>
  );
}

type Item = { id: string; name: string };

/** The Actions, Procedures and Flows a Run step may pick, where the
 * person may list them; otherwise the step takes an ID. */
function useItems(workspace: string, inTenant: boolean) {
  const [items, setItems] = useState<Record<string, Item[] | null>>({});
  useEffect(() => {
    if (inTenant) return;
    const q = "?workspace=" + workspace;
    for (const [kind, path] of [
      ["action", "/actions"],
      ["procedure", "/procedures"],
      ["flow", "/flows"],
    ])
      api<Item[]>(path + q)
        .then((list) =>
          setItems((s) => ({
            ...s,
            [kind]: list.map((i) => ({ id: i.id, name: i.name })),
          })),
        )
        .catch(() => setItems((s) => ({ ...s, [kind]: null })));
  }, [workspace, inTenant]);
  return items;
}

function RunbookPage({
  id,
  tab,
  list,
}: {
  id: string;
  tab: string;
  /** The address of the list it was opened from. */
  list: string;
}) {
  const [b, setB] = useState<Runbook | null>(null),
    [error, setError] = useState(""),
    [draft, setDraft] = useState<Definition | null>(null),
    [dirty, setDirty] = useState(false),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState<
      "publish" | "discard" | "delete" | "restore" | null
    >(null),
    [note, setNote] = useState(""),
    [starting, setStarting] = useState(false);
  const load = useCallback(async () => {
    try {
      const next = await api<Runbook>(`/runbooks/${id}`);
      setB(next);
      setDraft(next.draft ?? next.definition ?? { steps: [] });
      setDirty(false);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  const live = useLive([`api:/runbooks/${id}`], load, { dirty: () => dirty });
  const inTenant = useContext(InTenant);
  const items = useItems(b?.workspaceId ?? "", inTenant);
  if (!b || !draft)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the Runbook…" kind="detail" />
    );
  const edit = b.can.includes("edit") && !b.deletedAt;
  async function act(path: string, method: string, body: unknown) {
    setBusy(true);
    setError("");
    try {
      const next = await api<Runbook>(path, method, body);
      setB(next);
      setDraft(next.draft ?? next.definition ?? { steps: [] });
      setDirty(false);
      setConfirm(null);
      setNote("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const saveDraft = () =>
    act(`/runbooks/${b.id}`, "PUT", {
      name: b.name,
      description: b.description,
      folderId: b.folderId,
      draft,
      version: b.version,
    });
  const tabs = [
    { id: "steps", label: "Steps", badge: draft.steps.length },
    ...(inTenant
      ? []
      : [
          {
            id: "applies",
            label: "Applies To",
            badge: b.links.length || undefined,
          },
        ]),
    { id: "versions", label: "Versions", badge: b.published || undefined },
    { id: "runs", label: "Runs", badge: b.openRuns || undefined },
  ];
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Runbooks", onClick: () => go(list) },
          { label: b.name },
        ]}
        title={b.name}
        kind="Runbook"
        meta={
          <>
            {b.deletedAt
              ? "Deleted"
              : b.published
                ? `Version ${b.published}`
                : "Not published yet"}
            {b.draft && b.published > 0 && " · Draft with unpublished changes"}
            {b.draftBy && b.draft && (
              <>
                {" "}
                · Draft by {b.draftBy} <Ago at={b.draftAt!} />
              </>
            )}
            {b.description && ` · ${b.description}`}
          </>
        }
        actions={
          <>
            {!inTenant && (
              <AIHelperButton
                helper="docs_from_runbook"
                node="automation/runbooks"
                item={{ kind: "runbook", id: b.id, name: b.name }}
              />
            )}
            {b.can.includes("run") && b.published > 0 && !b.deletedAt && (
              <button className="primary" onClick={() => setStarting(true)}>
                <Play size={16} aria-hidden="true" />
                Start Run
              </button>
            )}
            {edit && (
              <>
                <Button
                  busyLabel="Saving…"
                  disabled={busy || !dirty}
                  onClick={() => saveDraft()}
                >
                  Save Draft
                </Button>
                <button
                  disabled={busy || dirty || !b.draft}
                  onClick={() => setConfirm("publish")}
                >
                  Publish
                </button>
                {b.draft && b.published > 0 && (
                  <button disabled={busy} onClick={() => setConfirm("discard")}>
                    Discard Draft
                  </button>
                )}
                <button disabled={busy} onClick={() => setConfirm("delete")}>
                  <Trash2 size={16} aria-hidden="true" />
                  Delete
                </button>
              </>
            )}
            {b.deletedAt && b.can.includes("edit") && (
              <button disabled={busy} onClick={() => setConfirm("restore")}>
                Restore
              </button>
            )}
          </>
        }
      />
      <ErrorBox error={confirm ? "" : error} />
      <LiveNotice stale={live.stale} onReload={() => void load()} />
      <Tabs
        label="Runbook"
        tabs={tabs}
        active={tab}
        onChange={(t) => go(runbookHash(b.id, t))}
      >
        {tab === "steps" &&
          (edit ? (
            <Editor
              definition={draft}
              items={items}
              onChange={(d) => {
                setDraft(d);
                setDirty(true);
              }}
            />
          ) : (
            <StepList definition={b.definition ?? draft} />
          ))}
        {tab === "applies" && (
          <AppliesTo runbook={b} edit={edit} onSaved={(next) => setB(next)} />
        )}
        {tab === "versions" && <Versions runbook={b} />}
        {tab === "runs" && <RunbookRuns runbook={b} />}
      </Tabs>
      {starting && <StartRun runbook={b} onClose={() => setStarting(false)} />}
      {confirm && (
        <Modal
          title={
            {
              publish: "Publish This Draft?",
              discard: "Discard This Draft?",
              delete: "Delete This Runbook?",
              restore: "Restore This Runbook?",
            }[confirm]
          }
          onClose={() => setConfirm(null)}
        >
          <ErrorBox error={error} />
          {confirm === "publish" && (
            <>
              <p>
                The draft becomes version {b.published + 1}. Runs already
                started keep the version they started on.
              </p>
              <PublishChanges before={b.definition} after={draft} />
              <Field
                label="Change note"
                hint="What changed, for the version history."
              >
                <textarea
                  rows={2}
                  maxLength={1000}
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
              </Field>
            </>
          )}
          {confirm === "discard" && (
            <p>
              The draft is removed and the Runbook stays at version{" "}
              {b.published}.
            </p>
          )}
          {confirm === "delete" && (
            <p>
              It stops being offered and cannot be run. Its versions and runs
              are kept, and it can be restored from Show Deleted Runbooks.
            </p>
          )}
          {confirm === "restore" && <p>It is offered and can be run again.</p>}
          <div className="form-actions">
            <button disabled={busy} onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void (confirm === "publish"
                  ? act(`/runbooks/${b.id}/publish`, "POST", {
                      version: b.version,
                      changeNote: note,
                    })
                  : confirm === "discard"
                    ? act(`/runbooks/${b.id}/draft`, "DELETE", {
                        version: b.version,
                      })
                    : confirm === "delete"
                      ? act(`/runbooks/${b.id}`, "DELETE", {
                          version: b.version,
                        })
                      : act(`/runbooks/${b.id}/restore`, "POST", {
                          version: b.version,
                        }))
              }
            >
              {busy ? "Working…" : "Confirm"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function PublishChanges({
  before,
  after,
}: {
  before?: Definition;
  after: Definition;
}) {
  const changes = compare(before, after).filter((c) => c.change !== "same");
  if (!changes.length) return null;
  return (
    <ul className="rb-changes">
      {changes.map((c) => (
        <li key={c.id} className={"rb-change " + c.change}>
          <span className="kind-tag">
            {c.change[0].toUpperCase() + c.change.slice(1)}
          </span>{" "}
          {c.title || c.id}
        </li>
      ))}
    </ul>
  );
}

/** A read-only view of a definition. */
function StepList({ definition }: { definition: Definition }) {
  return (
    <ol className="rb-steps">
      {definition.steps.map((s, i) => (
        <li key={s.id}>
          {s.section && <h3 className="rb-section">{s.section}</h3>}
          <div className="rb-step">
            <div className="rb-step-head">
              <span className="rb-number">{i + 1}</span>
              <strong>{s.title}</strong>
              <span className="kind-tag">{kindLabels[s.kind]}</span>
              {makesChange(s) && (
                <span className="kind-tag warn">Makes a Change</span>
              )}
              {s.optional && <span className="kind-tag">Optional</span>}
            </div>
            <Text source={s.body} />
          </div>
        </li>
      ))}
    </ol>
  );
}

function Editor({
  definition,
  items,
  onChange,
}: {
  definition: Definition;
  items: Record<string, Item[] | null>;
  onChange: (d: Definition) => void;
}) {
  const [selected, setSelected] = useState(0),
    [adding, setAdding] = useState<StepKind>("instruction");
  const inTenant = useContext(InTenant);
  const kinds = (Object.keys(kindLabels) as StepKind[]).filter(
    (k) => !inTenant || tenantKinds.includes(k),
  );
  const steps = definition.steps;
  const index = Math.min(selected, steps.length - 1);
  const set = (next: Step[]) => onChange({ steps: next });
  const update = (patch: Partial<Step>) =>
    set(steps.map((s, i) => (i === index ? { ...s, ...patch } : s)));
  const s = steps[index];
  return (
    <div className="rb-editor">
      <nav className="rb-outline" aria-label="Steps">
        <ol>
          {steps.map((x, i) => (
            <li key={x.id}>
              {x.section && (
                <span className="rb-outline-section">{x.section}</span>
              )}
              <button
                type="button"
                className={i === index ? "selected" : ""}
                aria-current={i === index}
                onClick={() => setSelected(i)}
              >
                <span className="rb-number">{i + 1}</span>
                {x.title || <em>Untitled {kindLabels[x.kind]}</em>}
                {makesChange(x) && (
                  <span className="rb-dot" title="Makes a change" />
                )}
              </button>
            </li>
          ))}
        </ol>
        <div className="rb-add">
          <select
            value={adding}
            onChange={(e) => setAdding(e.target.value as StepKind)}
            aria-label="Step kind"
          >
            {kinds.map((k) => (
              <option key={k} value={k}>
                {kindLabels[k]}
              </option>
            ))}
          </select>
          <button
            type="button"
            onClick={() => {
              set([
                ...steps.slice(0, index + 1),
                newStep(steps, adding),
                ...steps.slice(index + 1),
              ]);
              setSelected(index + 1);
            }}
          >
            <Plus size={16} aria-hidden="true" />
            Add Step
          </button>
        </div>
      </nav>
      {s ? (
        <div className="rb-step-editor">
          <div className="rb-step-tools">
            <span className="kind-tag">{kindLabels[s.kind]}</span>
            <HelpTip as="small" doc="runbooks">
              {kindHints[s.kind]}
            </HelpTip>
            <button
              type="button"
              aria-label="Move up"
              disabled={index === 0}
              onClick={() => {
                set(move(steps, index, -1));
                setSelected(index - 1);
              }}
            >
              <ArrowUp size={16} />
            </button>
            <button
              type="button"
              aria-label="Move down"
              disabled={index === steps.length - 1}
              onClick={() => {
                set(move(steps, index, 1));
                setSelected(index + 1);
              }}
            >
              <ArrowDown size={16} />
            </button>
            <button
              type="button"
              disabled={steps.length === 1}
              onClick={() => {
                set(steps.filter((_, i) => i !== index));
                setSelected(Math.max(0, index - 1));
              }}
            >
              <Trash2 size={16} aria-hidden="true" />
              Remove Step
            </button>
          </div>
          <Field label="Title">
            <input
              value={s.title}
              maxLength={120}
              onChange={(e) => update({ title: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="runbooks"
            label="Section"
            hint="Starts a new section at this step, such as Diagnose or Fix."
          >
            <input
              value={s.section ?? ""}
              maxLength={120}
              onChange={(e) => update({ section: e.target.value || undefined })}
            />
          </Field>
          <BodyField
            value={s.body ?? ""}
            onChange={(body) => update({ body: body || undefined })}
          />
          <div className="rb-flags">
            <label>
              <input
                type="checkbox"
                checked={!!s.optional}
                onChange={(e) =>
                  update({ optional: e.target.checked || undefined })
                }
              />{" "}
              Optional (may be skipped without a reason)
            </label>
            {!inTenant && (
              <label>
                <input
                  type="checkbox"
                  checked={makesChange(s)}
                  onChange={(e) =>
                    update({
                      changes:
                        e.target.checked === runsItem(s.kind)
                          ? undefined
                          : e.target.checked,
                    })
                  }
                />{" "}
                Makes a change (freeze windows block it)
              </label>
            )}
          </div>
          <KindFields
            step={s}
            steps={steps}
            index={index}
            items={items}
            update={update}
          />
        </div>
      ) : (
        <Empty
          title="No Steps"
          action={
            <button
              type="button"
              onClick={() => {
                set([
                  ...steps.slice(0, index + 1),
                  newStep(steps, adding),
                  ...steps.slice(index + 1),
                ]);
                setSelected(index + 1);
              }}
            >
              Add Step
            </button>
          }
        >
          Add a step to begin.
        </Empty>
      )}
    </div>
  );
}

function BodyField({
  value,
  onChange,
}: {
  value: string;
  onChange: (v: string) => void;
}) {
  const [preview, setPreview] = useState(false);
  return (
    <div className="field">
      <div className="rb-write">
        <span>Text (Markdown)</span>
        <button
          type="button"
          className={preview ? "" : "selected"}
          onClick={() => setPreview(false)}
        >
          Write
        </button>
        <button
          type="button"
          className={preview ? "selected" : ""}
          onClick={() => setPreview(true)}
        >
          Preview
        </button>
      </div>
      {preview ? (
        value.trim() ? (
          <Text source={value} />
        ) : (
          <p className="rb-muted">Nothing to preview.</p>
        )
      ) : (
        <textarea
          aria-label="Text (Markdown)"
          rows={8}
          value={value}
          maxLength={16384}
          onChange={(e) => onChange(e.target.value)}
          placeholder="What to do, with commands in code blocks and links."
        />
      )}
    </div>
  );
}

function KindFields({
  step: s,
  steps,
  index,
  items,
  update,
}: {
  step: Step;
  steps: Step[];
  index: number;
  items: Record<string, Item[] | null>;
  update: (p: Partial<Step>) => void;
}) {
  const inTenant = useContext(InTenant);
  const [args, setArgs] = useState(JSON.stringify(s.arguments ?? {}, null, 2)),
    [argsProblem, setArgsProblem] = useState("");
  useEffect(() => {
    setArgs(JSON.stringify(s.arguments ?? {}, null, 2));
    setArgsProblem("");
  }, [s.id]);
  if (s.kind === "check") {
    const answers = s.answers ?? [];
    return (
      <fieldset className="rb-fieldset">
        <legend>Answers</legend>
        {answers.map((a, i) => (
          <div className="rb-row" key={i}>
            <input
              aria-label={`Answer ${i + 1}`}
              value={a.label}
              maxLength={80}
              onChange={(e) =>
                update({
                  answers: answers.map((x, j) =>
                    j === i ? { ...x, label: e.target.value } : x,
                  ),
                })
              }
            />
            <label>
              <input
                type="checkbox"
                checked={a.pass}
                onChange={(e) =>
                  update({
                    answers: answers.map((x, j) =>
                      j === i ? { ...x, pass: e.target.checked } : x,
                    ),
                  })
                }
              />{" "}
              Passes
            </label>
            <button
              type="button"
              disabled={answers.length <= 2}
              onClick={() =>
                update({ answers: answers.filter((_, j) => j !== i) })
              }
            >
              Remove
            </button>
          </div>
        ))}
        <button
          type="button"
          disabled={answers.length >= 8}
          onClick={() =>
            update({ answers: [...answers, { label: "", pass: false }] })
          }
        >
          Add Answer
        </button>
        <label className="rb-inline">
          <input
            type="checkbox"
            checked={!!s.noteRequired}
            onChange={(e) =>
              update({ noteRequired: e.target.checked || undefined })
            }
          />{" "}
          A note is required
        </label>
        <Field
          helpDoc="runbooks"
          label="If this fails"
          hint="Shown when a failing answer is given: where to go, or whom to call."
        >
          <textarea
            rows={2}
            value={s.onFail ?? ""}
            onChange={(e) => update({ onFail: e.target.value || undefined })}
          />
        </Field>
      </fieldset>
    );
  }
  if (s.kind === "input") {
    const fields = s.fields ?? [];
    const set = (i: number, patch: object) =>
      update({
        fields: fields.map((f, j) => (j === i ? { ...f, ...patch } : f)),
      });
    return (
      <fieldset className="rb-fieldset">
        <legend>Fields</legend>
        {fields.map((f, i) => (
          <div className="rb-row" key={i}>
            <input
              aria-label="Label"
              placeholder="Label"
              value={f.label}
              onChange={(e) => set(i, { label: e.target.value })}
            />
            <input
              aria-label="Name"
              placeholder="name"
              value={f.name}
              onChange={(e) => set(i, { name: e.target.value })}
            />
            <select
              aria-label="Type"
              value={f.type}
              onChange={(e) =>
                set(i, {
                  type: e.target.value,
                  choices: e.target.value === "choice" ? ["", ""] : undefined,
                })
              }
            >
              <option value="text">Text</option>
              <option value="number">Number</option>
              <option value="choice">Choice</option>
              {!inTenant && (
                <option value="secret">Shared Value (secret)</option>
              )}
            </select>
            {f.type === "choice" && (
              <input
                aria-label="Choices"
                placeholder="Choices, comma-separated"
                value={(f.choices ?? []).join(",")}
                onChange={(e) => set(i, { choices: e.target.value.split(",") })}
              />
            )}
            <label>
              <input
                type="checkbox"
                checked={!!f.required}
                onChange={(e) =>
                  set(i, { required: e.target.checked || undefined })
                }
              />{" "}
              Required
            </label>
            <button
              type="button"
              disabled={fields.length <= 1}
              onClick={() =>
                update({ fields: fields.filter((_, j) => j !== i) })
              }
            >
              Remove
            </button>
          </div>
        ))}
        <button
          type="button"
          disabled={fields.length >= 16}
          onClick={() =>
            update({
              fields: [
                ...fields,
                { name: `value${fields.length + 1}`, label: "", type: "text" },
              ],
            })
          }
        >
          Add Field
        </button>
        <HelpTip doc="runbooks" className="rb-muted">
          Later steps use a field as <code>{"{{inputs.name}}"}</code>. Secret
          fields take the name of a shared value, never the secret itself.
        </HelpTip>
      </fieldset>
    );
  }
  if (runsItem(s.kind)) {
    const list = items[s.kind];
    const known = inputsBefore(steps, index);
    return (
      <fieldset className="rb-fieldset">
        <legend>{kindLabels[s.kind]}</legend>
        {list ? (
          <Field
            label={
              s.kind === "action"
                ? "Action"
                : s.kind === "procedure"
                  ? "Procedure"
                  : "Flow"
            }
          >
            <select
              value={s.item ?? ""}
              onChange={(e) => update({ item: e.target.value || undefined })}
            >
              <option value="">Choose…</option>
              {list.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name}
                </option>
              ))}
              {s.item && !list.some((i) => i.id === s.item) && (
                <option value={s.item}>{s.item}</option>
              )}
            </select>
          </Field>
        ) : (
          <Field
            helpDoc="runbooks"
            label="ID"
            hint="You cannot list these here; paste the ID."
          >
            <input
              value={s.item ?? ""}
              onChange={(e) =>
                update({ item: e.target.value.trim() || undefined })
              }
            />
          </Field>
        )}
        {s.kind !== "procedure" && (
          <Field
            label="Arguments (JSON)"
            keepHint
            hint={
              argsProblem ||
              `Placeholders: {{subject.id}}, {{subject.name}}, {{subject.serverId}}, {{incident.number}}, {{run.number}}${known.length ? ", " + known.map((n) => `{{inputs.${n}}}`).join(", ") : ""}.`
            }
          >
            <textarea
              rows={4}
              value={args}
              onChange={(e) => {
                setArgs(e.target.value);
                try {
                  const v = JSON.parse(e.target.value || "{}");
                  if (!v || typeof v !== "object" || Array.isArray(v))
                    throw new Error();
                  setArgsProblem("");
                  update({ arguments: Object.keys(v).length ? v : undefined });
                } catch {
                  setArgsProblem("Arguments must be a JSON object");
                }
              }}
            />
          </Field>
        )}
        <Field
          helpDoc="runbooks"
          label="Pass when"
          hint="Optional. A Flow expression over result, such as result.healthy === true."
        >
          <input
            value={s.passWhen ?? ""}
            onChange={(e) => update({ passWhen: e.target.value || undefined })}
          />
        </Field>
      </fieldset>
    );
  }
  if (s.kind === "approval") {
    return (
      <fieldset className="rb-fieldset">
        <legend>Approvers</legend>
        <Field
          label="Workspace groups"
          hint="Comma-separated. Empty lets any workspace member approve."
        >
          <input
            value={(s.groups ?? []).join(", ")}
            onChange={(e) =>
              update({
                groups: e.target.value
                  .split(",")
                  .map((g) => g.trim())
                  .filter(Boolean),
              })
            }
          />
        </Field>
        <div className="rb-flags">
          {["admin", "operator"].map((r) => (
            <label key={r}>
              <input
                type="checkbox"
                checked={(s.roles ?? []).includes(r)}
                onChange={(e) =>
                  update({
                    roles: e.target.checked
                      ? [...(s.roles ?? []), r]
                      : (s.roles ?? []).filter((x) => x !== r),
                  })
                }
              />{" "}
              {r === "admin" ? "Administrators" : "Operators"}
            </label>
          ))}
        </div>
        <Field label="Wait (hours)">
          <input
            type="number"
            min={1}
            max={720}
            value={s.hours ?? 24}
            onChange={(e) => update({ hours: Number(e.target.value) || 24 })}
          />
        </Field>
        <HelpTip doc="runbooks" className="rb-muted">
          Whoever asks for the approval never approves it.
        </HelpTip>
      </fieldset>
    );
  }
  return null;
}

function AppliesTo({
  runbook: b,
  edit,
  onSaved,
}: {
  runbook: Runbook;
  edit: boolean;
  onSaved: (b: Runbook) => void;
}) {
  const [links, setLinks] = useState<Link[]>(b.links),
    [kind, setKind] = useState("environment"),
    [ref, setRef] = useState(""),
    [options, setOptions] = useState<Record<string, Item[]>>({
      workspace: workspaceAreas
        .filter((a) => copiedIn(a, "Runbooks"))
        .map((a) => ({ id: areaIds[a], name: areaTitle(a) })),
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => setLinks(b.links), [b.links]);
  useEffect(() => {
    if (!edit) return;
    api<{ id: string; name: string }[]>("/environments")
      .then((l) => setOptions((o) => ({ ...o, environment: l })))
      .catch(() => undefined);
    api<{ id: string; name: string }[]>("/stacks")
      .then((l) => setOptions((o) => ({ ...o, stack: l })))
      .catch(() => undefined);
    api<{ id: string; name: string }[]>("/alerters")
      .then((l) => setOptions((o) => ({ ...o, alerter: l })))
      .catch(() => undefined);
  }, [edit]);
  async function save(next: Link[]) {
    setBusy(true);
    try {
      onSaved(
        await api<Runbook>(`/runbooks/${b.id}/links`, "PUT", { links: next }),
      );
      setError("");
      setRef("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <HelpTip doc="runbooks" className="rb-muted">
        Where this Runbook is offered: on these Servers&rsquo; and Stacks&rsquo;
        pages, and on incidents that name them or come from these alert types.
        Notifications sent through linked Alerters link to it. A linked
        workspace lists it in its own Runbooks tab.
      </HelpTip>
      <ErrorBox error={error} />
      {links.length === 0 ? (
        <Empty title="Not Linked Yet">
          Link a Server, Stack, tag or alert type so incidents suggest it.
        </Empty>
      ) : (
        <ul className="inc-list">
          {links.map((l) => (
            <li key={l.kind + l.ref}>
              <span className="kind-tag">{linkLabels[l.kind] ?? l.kind}</span>{" "}
              {linkName(l)}
              {edit && (
                <Button
                  busyLabel="Removing…"
                  type="button"
                  className="small"
                  disabled={busy}
                  onClick={() => save(links.filter((x) => x !== l))}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && (
        <div className="rb-row rb-link-add">
          <select
            aria-label="Link kind"
            value={kind}
            onChange={(e) => {
              setKind(e.target.value);
              setRef("");
            }}
          >
            {Object.entries(linkLabels).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
          {options[kind] ? (
            <select
              aria-label="Linked item"
              value={ref}
              onChange={(e) => setRef(e.target.value)}
            >
              <option value="">Choose…</option>
              {options[kind].map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
          ) : (
            <input
              aria-label="Reference"
              placeholder={
                kind === "alert-type"
                  ? "uptime.down"
                  : kind === "tag"
                    ? "production"
                    : "ID"
              }
              value={ref}
              onChange={(e) => setRef(e.target.value)}
            />
          )}
          <button
            type="button"
            disabled={busy || !ref.trim()}
            onClick={() => void save([...links, { kind, ref: ref.trim() }])}
          >
            Add Link
          </button>
        </div>
      )}
    </>
  );
}

function Versions({ runbook: b }: { runbook: Runbook }) {
  const [list, setList] = useState<Version[] | null>(null),
    [open, setOpen] = useState<{ v: Version; before?: Definition } | null>(
      null,
    ),
    [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<Version[]>(`/runbooks/${b.id}/versions`)
        .then(setList)
        .catch((e) => setError(message(e))),
    [b.id],
  );
  useEffect(() => {
    void load();
  }, [load, b.published]);
  async function view(v: Version) {
    try {
      const full = await api<Version>(
        `/runbooks/${b.id}/versions/${v.version}`,
      );
      const before =
        v.version > 1
          ? (await api<Version>(`/runbooks/${b.id}/versions/${v.version - 1}`))
              .definition
          : undefined;
      setOpen({ v: full, before });
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {list === null ? (
        <LoadingPlaceholder label="Loading versions…" />
      ) : list.length === 0 ? (
        <Empty title="Not Published Yet">
          Publish the draft to make version 1.
        </Empty>
      ) : (
        <TableWrap label="Versions">
          <table className="rb-table">
            <thead>
              <tr>
                <th>Version</th>
                <th>Change Note</th>
                <th>Published</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.map((v) => (
                <tr key={v.version}>
                  <td>Version {v.version}</td>
                  <td>{v.changeNote || "No note"}</td>
                  <td>
                    {v.publishedBy} <Ago at={v.publishedAt} />
                  </td>
                  <td>
                    <button
                      type="button"
                      className="small"
                      onClick={() => void view(v)}
                    >
                      View
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {open && open.v.definition && (
        <Modal
          title={`Version ${open.v.version}`}
          wide
          onClose={() => setOpen(null)}
        >
          {open.v.version > 1 && (
            <>
              <h3>Changes From Version {open.v.version - 1}</h3>
              <PublishChanges before={open.before} after={open.v.definition} />
            </>
          )}
          <StepList definition={open.v.definition} />
        </Modal>
      )}
    </>
  );
}

function RunbookRuns({ runbook: b }: { runbook: Runbook }) {
  const [runs, setRuns] = useState<Run[] | null>(null),
    [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<{ runs: Run[] }>(`/runbook-runs?runbook=${b.id}`)
        .then((r) => setRuns(r.runs))
        .catch((e) => setError(message(e))),
    [b.id],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/runbook-runs", `api:/runbooks/${b.id}`], load);
  return (
    <>
      <ErrorBox error={error} />
      {runs === null ? (
        <LoadingPlaceholder label="Loading runs…" />
      ) : runs.length === 0 ? (
        <Empty title="Not Run Yet">Nobody has run it yet.</Empty>
      ) : (
        <ul className="inc-list rb-runs">
          {runs.map((r) => (
            <RunRow key={r.id} run={r} />
          ))}
        </ul>
      )}
    </>
  );
}

function RunPage({ number, list }: { number: string; list: string }) {
  const [run, setRun] = useState<Run | null>(null),
    [error, setError] = useState(""),
    [ending, setEnding] = useState<"finish" | "fail" | "abandon" | null>(null),
    [copied, setCopied] = useState(false);
  const load = useCallback(async () => {
    try {
      setRun(await api<Run>(`/runbook-runs/${number}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [number]);
  useEffect(() => {
    void load();
  }, [load]);
  const jobs =
    run?.steps
      ?.filter((s) => s.state === "running" && s.jobId)
      .map((s) => `job:${s.jobId}`) ?? [];
  useLive(
    [
      `api:/runbook-runs/${number}`,
      ...(run ? [`api:/runbook-runs/${run.id}`] : []),
      ...jobs,
      "api:/approvals",
    ],
    load,
  );
  if (!run)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the run…" kind="detail" />
    );
  const current = currentStep(run);
  const complete = run.steps?.every(
    (s) => s.state === "done" || s.state === "skipped",
  );
  return (
    <>
      <ResourceHeader
        crumbs={[
          {
            label: "Runbooks",
            onClick: () =>
              go(list + (list.includes("?") ? "&" : "?") + "tab=runs"),
          },
          {
            label: run.runbookName,
            onClick: () => go(runbookHash(run.runbookId)),
          },
          { label: `RUN-${run.number}` },
        ]}
        title={run.title}
        kind={run.test ? "Test Run" : "Runbook Run"}
        meta={
          <>
            <Status tone={runTone(run.state)}>{runWords[run.state]}</Status> ·{" "}
            {run.progress.done} of {run.progress.total} steps · Started by{" "}
            {run.startedBy} <Ago at={run.startedAt} />
            {run.subject &&
              ` · ${run.subject.kind === "stack" ? "Stack" : "Server"} ${run.subject.name}`}
            {run.incident && (
              <>
                {" "}
                ·{" "}
                <a href={`#incident/${run.incident.number}`}>
                  INC-{run.incident.number}
                </a>
              </>
            )}
            {" · "}
            {run.version ? `Version ${run.version}` : "Draft"}
            {run.version > 0 &&
              run.current > run.version &&
              ` (version ${run.current} is current)`}
          </>
        }
        actions={
          <>
            <button
              onClick={() => {
                void navigator.clipboard.writeText(summary(run)).then(() => {
                  setCopied(true);
                  setTimeout(() => setCopied(false), 2000);
                });
              }}
            >
              <Copy size={16} aria-hidden="true" />
              {copied ? "Copied" : "Copy Summary"}
            </button>
            {run.can.includes("act") && (
              <>
                <button
                  className="primary"
                  disabled={!complete}
                  onClick={() => setEnding("finish")}
                >
                  Finish Run
                </button>
                <button onClick={() => setEnding("fail")}>
                  Finish as Failed
                </button>
              </>
            )}
            {run.can.includes("run") && (
              <button onClick={() => setEnding("abandon")}>Abandon Run</button>
            )}
          </>
        }
      />
      <ErrorBox error={error} />
      {run.participants && run.participants.length > 1 && (
        <p className="rb-muted">With {run.participants.join(", ")}</p>
      )}
      {run.finishNote && (
        <Panel
          title={
            run.state === "abandoned" ? "Why It Was Abandoned" : "Closing Note"
          }
        >
          <p>
            {run.finishNote} <small>— {run.finishedBy}</small>
          </p>
        </Panel>
      )}
      <ol className="rb-steps rb-run">
        {run.definition?.steps.map((def, i) => {
          const s = run.steps?.find((x) => x.stepId === def.id);
          if (!s) return null;
          return (
            <li key={def.id}>
              {def.section && <h3 className="rb-section">{def.section}</h3>}
              <RunStepCard
                run={run}
                def={def}
                step={s}
                index={i}
                current={current?.stepId === def.id}
                onChanged={setRun}
                onStale={load}
              />
            </li>
          );
        })}
      </ol>
      {ending && (
        <EndRun
          run={run}
          kind={ending}
          onClose={() => setEnding(null)}
          onDone={setRun}
        />
      )}
    </>
  );
}

function EndRun({
  run,
  kind,
  onClose,
  onDone,
}: {
  run: Run;
  kind: "finish" | "fail" | "abandon";
  onClose: () => void;
  onDone: (r: Run) => void;
}) {
  const [note, setNote] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function end() {
    setBusy(true);
    try {
      onDone(
        await api<Run>(
          `/runbook-runs/${run.id}/${kind === "abandon" ? "abandon" : "finish"}`,
          "POST",
          {
            rev: run.rev,
            note,
            failed: kind === "fail",
          },
        ),
      );
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        kind === "finish"
          ? "Finish This Run?"
          : kind === "fail"
            ? "Finish This Run as Failed?"
            : "Abandon This Run?"
      }
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <p>
        {kind === "abandon"
          ? "Running steps are cancelled and waiting approvals withdrawn. The run and everything done in it are kept."
          : "The run is closed and kept with its history."}
      </p>
      <Field label={kind === "abandon" ? "Reason" : "Closing note"}>
        <textarea
          rows={3}
          maxLength={4000}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button disabled={busy} onClick={onClose}>
          Cancel
        </button>
        <button
          className="primary"
          disabled={busy || (kind === "abandon" && !note.trim())}
          onClick={() => void end()}
        >
          {busy ? "Working…" : "Confirm"}
        </button>
      </div>
    </Modal>
  );
}

function RunStepCard({
  run,
  def,
  step: s,
  index,
  current,
  onChanged,
  onStale,
}: {
  run: Run;
  def: Step;
  step: RunStep;
  index: number;
  current: boolean;
  onChanged: (r: Run) => void;
  onStale: () => void;
}) {
  const [note, setNote] = useState(""),
    [values, setValues] = useState<Record<string, string>>({}),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [open, setOpen] = useState(current),
    [skipping, setSkipping] = useState(false),
    [confirmRun, setConfirmRun] = useState(false);
  useEffect(
    () =>
      setOpen(
        current ||
          s.state === "failed" ||
          s.state === "running" ||
          s.state === "waiting",
      ),
    [current, s.state],
  );
  const act = run.can.includes("act");
  const runs = run.can.includes("run");
  const live = s.state === "pending" || s.state === "failed";
  async function send(action: string, body: Record<string, unknown> = {}) {
    setBusy(true);
    setError("");
    try {
      onChanged(
        await api<Run>(
          `/runbook-runs/${run.id}/steps/${def.id}/${action}`,
          "POST",
          { rev: run.rev, note, ...body },
        ),
      );
      setNote("");
      setSkipping(false);
      setConfirmRun(false);
    } catch (e) {
      const m = message(e);
      setError(m);
      if (m.includes("Someone else updated")) onStale();
    } finally {
      setBusy(false);
    }
  }
  const answer =
    (s.answer as { answer?: string; pass?: boolean } | undefined) ?? undefined;
  let controls: ReactNode = null;
  if (run.state === "running" && live && act) {
    if (def.kind === "instruction")
      controls = (
        <button
          className="primary"
          disabled={busy}
          onClick={() => void send("done")}
        >
          Mark Done
        </button>
      );
    else if (def.kind === "check")
      controls = (def.answers ?? []).map((a) => (
        <button
          key={a.label}
          className={a.pass ? "primary" : ""}
          disabled={busy || (def.noteRequired && !note.trim())}
          onClick={() => void send("answer", { answer: a.label })}
        >
          {a.label}
        </button>
      ));
    else if (def.kind === "input")
      controls = (
        <>
          {(def.fields ?? []).map((f) => (
            <Field
              helpDoc="runbooks"
              key={f.name}
              label={f.label + (f.required ? "" : " (optional)")}
              hint={
                f.type === "secret"
                  ? "The name of a shared value, never the secret itself."
                  : undefined
              }
            >
              {f.type === "choice" ? (
                <select
                  value={values[f.name] ?? ""}
                  onChange={(e) =>
                    setValues({ ...values, [f.name]: e.target.value })
                  }
                >
                  <option value="">Choose…</option>
                  {f.choices?.map((c) => (
                    <option key={c}>{c}</option>
                  ))}
                </select>
              ) : (
                <input
                  inputMode={f.type === "number" ? "decimal" : undefined}
                  autoComplete="off"
                  value={values[f.name] ?? ""}
                  onChange={(e) =>
                    setValues({ ...values, [f.name]: e.target.value })
                  }
                />
              )}
            </Field>
          ))}
          <button
            className="primary"
            disabled={busy}
            onClick={() =>
              void send("input", {
                values: Object.fromEntries(
                  Object.entries(values).filter(([, v]) => v !== ""),
                ),
              })
            }
          >
            Record
          </button>
        </>
      );
    else if (runsItem(def.kind) && runs)
      controls = confirmRun ? (
        <div className="rb-confirm">
          <p>
            This runs the{" "}
            {def.kind === "action"
              ? "Action"
              : def.kind === "procedure"
                ? "Procedure"
                : "Flow"}{" "}
            as you, with your access
            {def.arguments ? ", with these arguments:" : "."}
          </p>
          {def.arguments && (
            <pre className="rb-args">
              {JSON.stringify(def.arguments, null, 2)}
            </pre>
          )}
          <button
            className="primary"
            disabled={busy}
            onClick={() => void send("run")}
          >
            <Play size={16} aria-hidden="true" />
            {busy ? "Starting…" : s.state === "failed" ? "Run Again" : "Run"}
          </button>
          <button disabled={busy} onClick={() => setConfirmRun(false)}>
            Cancel
          </button>
        </div>
      ) : (
        <button className="primary" onClick={() => setConfirmRun(true)}>
          <Play size={16} aria-hidden="true" />
          {s.state === "failed" ? "Run Again" : "Run"}
        </button>
      );
    else if (def.kind === "approval" && runs)
      controls = (
        <button
          className="primary"
          disabled={busy}
          onClick={() => void send("approval")}
        >
          Request Approval
        </button>
      );
  }
  const statusLine = (
    <Status tone={stepTone(s.state)}>
      {stateWords[s.state]}
      {s.actor && s.state !== "pending" ? ` by ${s.actor}` : ""}
    </Status>
  );
  return (
    <div
      className={
        "rb-step state-surface " + s.state + (current ? " current" : "")
      }
    >
      <div className="rb-step-head">
        <span className="rb-number">{index + 1}</span>
        <button
          type="button"
          className="rb-step-title"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {def.title}
        </button>
        <span className="kind-tag">{kindLabels[def.kind]}</span>
        {makesChange(def) && (
          <span className="kind-tag warn">Makes a Change</span>
        )}
        {statusLine}
        {s.finishedAt && <Ago at={s.finishedAt} />}
        {s.claimedBy && <small>Assigned to {s.claimedBy}</small>}
      </div>
      {open && (
        <div className="rb-step-body">
          <Text source={def.body} />
          {answer?.answer && (
            <p>
              Answer: <strong>{answer.answer}</strong>
            </p>
          )}
          {s.state === "failed" && def.kind === "check" && def.onFail && (
            <div className="rb-onfail">
              <strong>If this fails</strong>
              <Text source={def.onFail} />
            </div>
          )}
          {def.kind === "input" && s.state === "done" && s.answer && (
            <dl className="rb-values">
              {(def.fields ?? []).map((f) =>
                (s.answer as Record<string, unknown>)[f.name] !== undefined ? (
                  <div key={f.name}>
                    <dt>{f.label}</dt>
                    <dd>
                      {String((s.answer as Record<string, unknown>)[f.name])}
                    </dd>
                  </div>
                ) : null,
              )}
            </dl>
          )}
          {s.note && (
            <p className="rb-note">
              {s.note} <small>— {s.actor}</small>
            </p>
          )}
          {s.message && <p className="rb-message">{s.message}</p>}
          {runsItem(def.kind) && (s.jobId || s.output) && (
            <StepOutput run={run} step={s} />
          )}
          <ErrorBox error={error} />
          {controls && <div className="rb-controls">{controls}</div>}
          {run.state === "running" && act && (
            <div className="rb-secondary">
              {live && (
                <>
                  {(def.kind === "instruction" || def.kind === "check") && (
                    <input
                      aria-label="Note"
                      placeholder={
                        def.noteRequired ? "Note (required)" : "Note (optional)"
                      }
                      value={note}
                      maxLength={4000}
                      onChange={(e) => setNote(e.target.value)}
                    />
                  )}
                  {skipping ? (
                    <>
                      {!(
                        def.kind === "instruction" || def.kind === "check"
                      ) && (
                        <input
                          aria-label="Reason"
                          placeholder={
                            def.optional
                              ? "Reason (optional)"
                              : "Why you are skipping it"
                          }
                          value={note}
                          onChange={(e) => setNote(e.target.value)}
                        />
                      )}
                      <button
                        disabled={busy || (!def.optional && !note.trim())}
                        onClick={() => void send("skip")}
                      >
                        Skip Step
                      </button>
                      <button onClick={() => setSkipping(false)}>Cancel</button>
                    </>
                  ) : (
                    ((!runsItem(def.kind) && def.kind !== "approval") ||
                      runs) && (
                      <button onClick={() => setSkipping(true)}>Skip…</button>
                    )
                  )}
                </>
              )}
              {s.state === "failed" &&
                (def.kind === "check" ||
                  def.kind === "input" ||
                  def.kind === "instruction" ||
                  runs) && (
                  <Button
                    busyLabel="Retrying…"
                    disabled={busy}
                    onClick={() => send("retry")}
                  >
                    Retry
                  </Button>
                )}
              {(s.state === "running" || s.state === "waiting") && runs && (
                <button disabled={busy} onClick={() => void send("cancel")}>
                  Cancel
                </button>
              )}
            </div>
          )}
          {(s.attempts?.length ?? 0) > 0 && (
            <details className="rb-attempts">
              <summary>Earlier Attempts ({s.attempts!.length})</summary>
              <ul>
                {s.attempts!.map((a) => (
                  <li key={a.attempt}>
                    Attempt {a.attempt + 1}: {stateWords[a.state]}
                    {a.actor && ` by ${a.actor}`}
                    {a.message && ` — ${a.message}`}
                    {a.note && ` — ${a.note}`}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      )}
    </div>
  );
}

function StepOutput({ run, step }: { run: Run; step: RunStep }) {
  const [out, setOut] = useState<string | null>(null),
    [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<{ output: string }>(
        `/runbook-runs/${run.id}/steps/${step.stepId}/output`,
      )
        .then((o) => {
          setOut(o.output);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [run.id, step.stepId],
  );
  useEffect(() => {
    void load();
  }, [load, step.state, step.attempt]);
  // While it runs, its output grows: read it again every few seconds.
  useEffect(() => {
    if (step.state !== "running") return;
    return poll(() => void load(), 3000);
  }, [step.state, load]);
  return (
    <div className="rb-output">
      <div className="rb-output-head">
        <span>Output</span>
        {step.jobId && (
          <a href={`#Executions?job=${step.jobId}`}>Open Execution</a>
        )}
      </div>
      {error ? (
        <p className="rb-muted">{error}</p>
      ) : (
        <pre>
          {out ||
            (step.state === "running" ? "Waiting for output…" : "No output")}
        </pre>
      )}
    </div>
  );
}
