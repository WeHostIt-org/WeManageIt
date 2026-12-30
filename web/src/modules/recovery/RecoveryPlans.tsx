// Recovery plans (docs/RECOVERY.md#recovery-plans): build plans of stages
// and steps that reuse Actions, Procedures, Flows, Runbooks and backup
// restores, check them with a dry run, and publish versions (with an
// Approval where the settings ask for one). Start Run opens a run of the
// published version (RecoveryRuns.tsx shows it).
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Archive,
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Download,
  FileUp,
  GitCompare,
  Pencil,
  Play,
  Plus,
  RotateCcw,
  FlaskConical,
  ShieldCheck,
  Trash2,
  Undo2,
  Upload,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  applySuggestion,
  changeText,
  cleanStep,
  emptyDefinition,
  isDestructive,
  issueTone,
  itemKind,
  mayBeDestructive,
  retryable,
  moveStage,
  moveStep,
  newID,
  planStatus,
  plansLink,
  refName,
  removeStep,
  stepCount,
  stepFields,
  stepProblems,
  stepTitle,
  stepTypeLabels,
  switchesTraffic,
  variablesIn,
  waitCandidates,
  probeHelp,
  probeLabels,
  verifyRestores,
  type Probe,
  type Catalog,
  type CatalogEntry,
  type Change,
  type Definition,
  type DocLink,
  docLinkValid,
  type Plan,
  type PlanSummary,
  type Step,
  type RecordChange,
  type StepType,
  type Suggestion,
  type Validation,
  type VersionInfo,
} from "./planModel";
import { kindLabel } from "./model";
import StartRun from "./StartRun";
import StartDrill from "./StartDrill";
import { runsLink } from "./runModel";
import "./recovery.css";

function planFromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("plan") ?? ""
  );
}

export default function RecoveryPlansPage() {
  const [planID, setPlanID] = useState(planFromHash);
  useEffect(() => {
    const on = () => setPlanID(planFromHash());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const open = (id: string) => {
    location.hash = plansLink(id);
    setPlanID(id);
  };
  return planID ? (
    <PlanEditor id={planID} onBack={() => open("")} />
  ) : (
    <PlanList onOpen={open} />
  );
}

async function downloadText(path: string, filename: string) {
  const response = await fetch("/api" + path, { credentials: "same-origin" });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "Export failed");
  }
  const url = URL.createObjectURL(await response.blob());
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function PlanList({ onOpen }: { onOpen: (id: string) => void }) {
  const [plans, setPlans] = useState<PlanSummary[] | null>(null),
    [canManage, setCanManage] = useState(false),
    [archived, setArchived] = useState(false),
    [error, setError] = useState(""),
    [dialog, setDialog] = useState<"" | "new" | "yaml" | "runbook">(""),
    [next, setNext] = useState("");
  const page = useCallback(
    (after: string) =>
      api<{ plans: PlanSummary[]; next: string; canManage: boolean }>(
        "/recovery/plans?" +
          new URLSearchParams({
            ...(archived ? { archived: "true" } : {}),
            ...(after ? { after } : {}),
          }).toString(),
      ),
    [archived],
  );
  const load = useCallback(async () => {
    try {
      const r = await page("");
      setPlans(r.plans);
      setNext(r.next);
      setCanManage(r.canManage);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [page]);
  async function more() {
    try {
      const r = await page(next);
      setPlans((list) => [...(list ?? []), ...r.plans]);
      setNext(r.next);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, { dirty: () => dialog !== "" });
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="BACKUP & RECOVERY"
        title="Recovery Plans"
        description="Stages and steps that bring services back, checked with a dry run and published as versions. Running plans comes in a later release."
      />
      <ErrorBox error={error} />
      <div className="toolbar" role="group" aria-label="Plans">
        {canManage && (
          <>
            <button
              type="button"
              className="primary"
              onClick={() => setDialog("new")}
            >
              <Plus size={16} aria-hidden="true" /> New Plan
            </button>
            <button type="button" onClick={() => setDialog("yaml")}>
              <Upload size={16} aria-hidden="true" /> Import YAML
            </button>
            <button type="button" onClick={() => setDialog("runbook")}>
              <FileUp size={16} aria-hidden="true" /> Import Runbook
            </button>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={archived}
            onChange={(e) => setArchived(e.target.checked)}
          />{" "}
          Show Archived
        </label>
      </div>
      {!plans ? (
        !error && <LoadingPlaceholder label="Loading…" kind="table" />
      ) : plans.length === 0 ? (
        <Empty title={archived ? "No Archived Plans" : "No Plans"}>
          {archived
            ? "Archived plans you can see appear here."
            : "Plans you can see appear here."}
        </Empty>
      ) : (
        <Panel title="Plans" meta={`${plans.length}`} flush>
          <div className="table-scroll">
            <table aria-label="Recovery plans">
              <thead>
                <tr>
                  <th>Plan</th>
                  <th>Status</th>
                  <th className="numeric">Stages</th>
                  <th className="numeric">Steps</th>
                  <th>Updated</th>
                </tr>
              </thead>
              <tbody>
                {plans.map((p) => {
                  const [text, tone] = planStatus(p);
                  return (
                    <tr key={p.id}>
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => onOpen(p.id)}
                        >
                          {p.name}
                        </button>
                        {p.description && (
                          <div className="muted">{p.description}</div>
                        )}
                      </td>
                      <td>
                        <Status tone={tone}>{text}</Status>
                      </td>
                      <td className="numeric">{p.stages}</td>
                      <td className="numeric">{p.steps}</td>
                      <td>
                        <Ago at={p.updatedAt} />
                        <div className="muted">{p.updatedBy}</div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {next && (
            <div className="form-actions">
              <button type="button" onClick={() => void more()}>
                Show More
              </button>
            </div>
          )}
        </Panel>
      )}
      {dialog === "new" && (
        <NewPlan onClose={() => setDialog("")} onCreated={(id) => onOpen(id)} />
      )}
      {dialog === "yaml" && (
        <ImportYAML
          onClose={() => setDialog("")}
          onCreated={(id) => onOpen(id)}
        />
      )}
      {dialog === "runbook" && (
        <ImportRunbook
          onClose={() => setDialog("")}
          onCreated={(id) => onOpen(id)}
        />
      )}
    </>
  );
}

function useCatalog(enabled: boolean) {
  const [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    if (!enabled) return;
    api<Catalog>("/recovery/catalog")
      .then(setCatalog)
      .catch((e) => setError(message(e)));
  }, [enabled]);
  return { catalog, error };
}

function NewPlan({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  const { catalog, error: catalogError } = useCatalog(true);
  const [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [from, setFrom] = useState<"empty" | "services">("empty"),
    [query, setQuery] = useState(""),
    [chosen, setChosen] = useState<Set<string>>(new Set()),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const services = (catalog?.services ?? []).filter((s) =>
    s.name.toLowerCase().includes(query.trim().toLowerCase()),
  );
  async function create() {
    setBusy(true);
    try {
      const p = await api<Plan>("/recovery/plans", "POST", {
        name,
        description,
        ...(from === "services"
          ? { services: [...chosen] }
          : { definition: emptyDefinition() }),
      });
      onCreated(p.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const problems = [
    ...(name.trim() ? [] : ["Give the plan a name."]),
    ...(from === "services" && chosen.size === 0
      ? ["Pick at least one service."]
      : []),
  ];
  return (
    <Modal title="New Plan" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <ErrorBox error={error || catalogError} />
        <Field label="Name" required>
          <input
            maxLength={120}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <textarea
            maxLength={2000}
            rows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <fieldset className="recovery-choice">
          <legend>Start From</legend>
          <label className="check">
            <input
              type="radio"
              name="from"
              checked={from === "empty"}
              onChange={() => setFrom("empty")}
            />{" "}
            An Empty Plan
          </label>
          <label className="check">
            <input
              type="radio"
              name="from"
              checked={from === "services"}
              onChange={() => setFrom("services")}
            />{" "}
            Services
            <small className="help-text">
              One stage per level of the service map, what others depend on
              first.
            </small>
          </label>
        </fieldset>
        {from === "services" && (
          <>
            <Field label="Search Services">
              <input
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </Field>
            <ul className="plain-list recovery-pick" aria-label="Services">
              {services.map((s) => (
                <li key={s.id}>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={chosen.has(s.id)}
                      onChange={(e) => {
                        const next = new Set(chosen);
                        if (e.target.checked) next.add(s.id);
                        else next.delete(s.id);
                        setChosen(next);
                      }}
                    />{" "}
                    {s.name}{" "}
                    <span className="muted">{kindLabel(s.kind ?? "")}</span>
                  </label>
                </li>
              ))}
              {catalog && services.length === 0 && (
                <li className="muted">No services match.</li>
              )}
            </ul>
          </>
        )}
        {problems.length > 0 && (
          <ul className="notice warning plain-list" role="status">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || problems.length > 0}
          >
            Create Plan
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ImportYAML({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  const [yaml, setYaml] = useState(""),
    [name, setName] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit() {
    setBusy(true);
    try {
      const p = await api<Plan>("/recovery/plans/import", "POST", {
        yaml,
        name,
      });
      onCreated(p.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Import YAML" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <ErrorBox error={error} />
        <p className="help-text">
          A plan exported from WeManageIt, up to 512 KiB. It may refer only to
          what you may use.
        </p>
        <Field label="File">
          <input
            type="file"
            accept=".yaml,.yml,application/yaml,text/yaml"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (!f) return;
              if (f.size > 512 * 1024) {
                setError("The file is larger than 512 KiB.");
                return;
              }
              void f.text().then(setYaml);
            }}
          />
        </Field>
        <Field label="YAML">
          <textarea
            className="recovery-code"
            rows={10}
            value={yaml}
            onChange={(e) => setYaml(e.target.value)}
            spellCheck={false}
          />
        </Field>
        <Field label="Name" hint="Empty keeps the name in the file.">
          <input
            maxLength={120}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !yaml.trim()}
          >
            Import Plan
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ImportRunbook({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  const { catalog, error: catalogError } = useCatalog(true);
  const [runbook, setRunbook] = useState(""),
    [name, setName] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit() {
    setBusy(true);
    try {
      const p = await api<Plan>("/recovery/plans/import-runbook", "POST", {
        runbook,
        name,
      });
      onCreated(p.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Import Runbook" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <ErrorBox error={error || catalogError} />
        <p className="help-text">
          Each section becomes a stage. Steps that run what you may run stay
          runnable; the others become manual steps.
        </p>
        <Field label="Runbook" required>
          <select value={runbook} onChange={(e) => setRunbook(e.target.value)}>
            <option value="">Pick a Runbook</option>
            {(catalog?.runbooks ?? []).map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Name" hint="Empty uses the Runbook's name.">
          <input
            maxLength={120}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy || !runbook}>
            Import Runbook
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Drag = { stage: number; index: number } | null;

function PlanEditor({ id, onBack }: { id: string; onBack: () => void }) {
  const [plan, setPlan] = useState<Plan | null>(null),
    [draft, setDraft] = useState<Definition | null>(null),
    [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [dirty, setDirty] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [editing, setEditing] = useState<{ stage: number; step: Step } | null>(
      null,
    ),
    [publishing, setPublishing] = useState(false),
    [starting, setStarting] = useState(false),
    [drilling, setDrilling] = useState(false),
    [drag, setDrag] = useState<Drag>(null);
  const canEdit = !!plan?.canEdit;
  const { catalog } = useCatalog(canEdit);
  const load = useCallback(async () => {
    try {
      const p = await api<Plan>("/recovery/plans/" + encodeURIComponent(id));
      setPlan(p);
      // While a publish waits, the page shows exactly what waits.
      setDraft(p.pending ? p.pending.definition : p.draft);
      setName(p.name);
      setDescription(p.description);
      setDirty(false);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, {
    dirty: () => dirty || editing !== null || publishing || starting,
  });
  const change = (d: Definition) => {
    setDraft(d);
    setDirty(true);
    setNotice("");
  };
  async function save() {
    if (!plan || !draft) return;
    setBusy(true);
    try {
      const p = await api<Plan>(
        "/recovery/plans/" + encodeURIComponent(plan.id),
        "PUT",
        {
          name,
          description,
          definition: draft,
          version: plan.version,
        },
      );
      setPlan(p);
      // While a publish waits, the page shows exactly what waits.
      setDraft(p.pending ? p.pending.definition : p.draft);
      setDirty(false);
      setNotice("Draft saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function act(path: string, done: string) {
    if (!plan) return;
    setBusy(true);
    try {
      await api(
        `/recovery/plans/${encodeURIComponent(plan.id)}/${path}`,
        "POST",
        {
          version: plan.version,
        },
      );
      setNotice(done);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // failback drafts the plan that goes back (docs/RECOVERY.md#failback)
  // and opens it.
  async function failback() {
    if (!plan) return;
    setBusy(true);
    try {
      const made = await api<Plan>(
        `/recovery/plans/${encodeURIComponent(plan.id)}/failback`,
        "POST",
        {},
      );
      location.hash = plansLink(made.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  if (!plan || !draft) {
    return (
      <>
        <button type="button" className="text-button" onClick={onBack}>
          <ArrowLeft size={16} aria-hidden="true" /> Recovery Plans
        </button>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading…" kind="table" />}
      </>
    );
  }
  const [statusText, statusTone] = planStatus(plan);
  const drop = (stage: number, index: number) => {
    if (drag) change(moveStep(draft, drag, { stage, index }));
    setDrag(null);
  };
  return (
    <>
      <button type="button" className="text-button" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Recovery Plans
      </button>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="RECOVERY PLAN"
        title={plan.name}
        description="Stages run in order; the steps of a stage may run side by side unless one waits for another."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {plan.pending && (
        <div className="notice warning" role="status">
          Version {plan.publishedVersion + 1} waits for approval, asked by{" "}
          {plan.pending.by}. This page shows the version that waits; the draft
          is locked until it is approved, rejected or withdrawn.
          {plan.canApprove &&
            " Check it and its dry run here, then answer the Approval in My Approvals."}
          {plan.canManage && (
            <>
              {" "}
              <button
                type="button"
                className="text-button"
                disabled={busy}
                onClick={() => void act("withdraw", "Publish withdrawn.")}
              >
                Withdraw
              </button>
            </>
          )}
        </div>
      )}
      {plan.archived && (
        <p className="notice warning" role="status">
          This plan is archived. Restore it to change it.
        </p>
      )}
      <div className="toolbar" role="group" aria-label="Plan actions">
        <Status tone={statusTone}>{statusText}</Status>
        {canEdit && (
          <>
            <button
              type="button"
              className="primary"
              disabled={busy || !dirty}
              onClick={() => void save()}
            >
              Save Draft
            </button>
            <button
              type="button"
              disabled={busy || dirty || !!plan.pending || !plan.changed}
              onClick={() => setPublishing(true)}
              title={dirty ? "Save the draft first" : undefined}
            >
              <ShieldCheck size={16} aria-hidden="true" /> Publish
            </button>
          </>
        )}
        {plan.publishedVersion > 0 && !plan.archived && (
          <button
            type="button"
            className="primary"
            onClick={() => setStarting(true)}
          >
            <Play size={16} aria-hidden="true" /> Start Run
          </button>
        )}
        {plan.publishedVersion > 0 && !plan.archived && (
          <button type="button" onClick={() => setDrilling(true)}>
            <FlaskConical size={16} aria-hidden="true" /> Start Drill
          </button>
        )}
        <a className="button" href={runsLink()}>
          Runs
        </a>
        <button
          type="button"
          onClick={() =>
            void downloadText(
              `/recovery/plans/${encodeURIComponent(plan.id)}/export`,
              "recovery-plan.yaml",
            ).catch((e) => setError(message(e)))
          }
        >
          <Download size={16} aria-hidden="true" /> Export YAML
        </button>
        {plan.canManage && !plan.archived && (
          <button
            type="button"
            disabled={busy || dirty}
            onClick={() => void failback()}
            title="Drafts a plan that goes back to the original site"
          >
            <Undo2 size={16} aria-hidden="true" /> Generate Failback
          </button>
        )}
        {plan.canManage ? (
          plan.archived ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => void act("restore", "Plan restored.")}
            >
              <RotateCcw size={16} aria-hidden="true" /> Restore
            </button>
          ) : (
            <button
              type="button"
              disabled={busy || dirty}
              onClick={() => void act("archive", "Plan archived.")}
            >
              <Archive size={16} aria-hidden="true" /> Archive
            </button>
          )
        ) : null}
      </div>
      {dirty && (
        <p className="notice warning" role="status">
          The draft has changes that are not saved.
        </p>
      )}
      {canEdit && (
        <div className="form-grid recovery-plan-head">
          <Field label="Name" required>
            <input
              maxLength={120}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setDirty(true);
              }}
            />
          </Field>
          <Field label="Description">
            <input
              maxLength={2000}
              value={description}
              onChange={(e) => {
                setDescription(e.target.value);
                setDirty(true);
              }}
            />
          </Field>
        </div>
      )}
      <div className="recovery-stages">
        {draft.stages.map((st, si) => (
          <Panel
            key={st.id}
            title={`Stage ${si + 1}: ${st.name}`}
            meta={`${st.steps.length} ${st.steps.length === 1 ? "step" : "steps"}`}
            action={
              canEdit ? (
                <span className="recovery-row-actions">
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Move stage ${st.name} up`}
                    disabled={si === 0}
                    onClick={() => change(moveStage(draft, si, -1))}
                  >
                    <ArrowUp size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Move stage ${st.name} down`}
                    disabled={si === draft.stages.length - 1}
                    onClick={() => change(moveStage(draft, si, 1))}
                  >
                    <ArrowDown size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove stage ${st.name}`}
                    disabled={st.steps.length > 0}
                    title={
                      st.steps.length > 0
                        ? "Move or remove its steps first"
                        : undefined
                    }
                    onClick={() =>
                      change({
                        ...draft,
                        stages: draft.stages.filter((_, i) => i !== si),
                      })
                    }
                  >
                    <Trash2 size={16} aria-hidden="true" />
                  </button>
                </span>
              ) : undefined
            }
          >
            {canEdit && (
              <Field label="Stage Name">
                <input
                  maxLength={120}
                  value={st.name}
                  onChange={(e) =>
                    change({
                      ...draft,
                      stages: draft.stages.map((x, i) =>
                        i === si ? { ...x, name: e.target.value } : x,
                      ),
                    })
                  }
                />
              </Field>
            )}
            {canEdit && (
              <div className="form-grid">
                <Field
                  label="Stage Owner"
                  hint="User name told when a step of this stage waits for a person."
                >
                  <input
                    maxLength={100}
                    autoComplete="off"
                    value={st.owner ?? ""}
                    onChange={(e) =>
                      change({
                        ...draft,
                        stages: draft.stages.map((x, i) =>
                          i === si
                            ? { ...x, owner: e.target.value || undefined }
                            : x,
                        ),
                      })
                    }
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!st.rollback}
                    onChange={(e) =>
                      change({
                        ...draft,
                        stages: draft.stages.map((x, i) =>
                          i === si
                            ? { ...x, rollback: e.target.checked || undefined }
                            : x,
                        ),
                      })
                    }
                  />{" "}
                  Rollback Stage
                  <small className="help-text">
                    Runs only when someone rolls a run back. Rollback stages
                    come last.
                  </small>
                </label>
              </div>
            )}
            {!canEdit && (st.owner || st.rollback) && (
              <p className="muted">
                {[
                  st.rollback && "Rollback stage",
                  st.owner && "Owner: " + st.owner,
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </p>
            )}
            <ol
              className="recovery-plan-steps"
              onDragOver={(e) => {
                if (drag) e.preventDefault();
              }}
              onDrop={(e) => {
                e.preventDefault();
                drop(si, st.steps.length);
              }}
            >
              {st.steps.length === 0 && (
                <li className="muted">No steps yet.</li>
              )}
              {st.steps.map((s, i) => (
                <li
                  key={s.id}
                  className="recovery-step"
                  draggable={canEdit}
                  onDragStart={() => setDrag({ stage: si, index: i })}
                  onDragEnd={() => setDrag(null)}
                  onDragOver={(e) => {
                    if (drag) e.preventDefault();
                  }}
                  onDrop={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    drop(si, i);
                  }}
                >
                  <div className="recovery-step-main">
                    <span className="recovery-step-type">
                      {stepTypeLabels[s.type]}
                    </span>
                    <strong>{s.title}</strong>
                    <StepSummary
                      plan={plan}
                      catalog={catalog}
                      draft={draft}
                      step={s}
                    />
                  </div>
                  {canEdit && (
                    <span className="recovery-row-actions">
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Edit ${s.title}`}
                        onClick={() => setEditing({ stage: si, step: s })}
                      >
                        <Pencil size={16} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Move ${s.title} up`}
                        disabled={si === 0 && i === 0}
                        onClick={() =>
                          change(
                            i > 0
                              ? moveStep(
                                  draft,
                                  { stage: si, index: i },
                                  { stage: si, index: i - 1 },
                                )
                              : moveStep(
                                  draft,
                                  { stage: si, index: i },
                                  {
                                    stage: si - 1,
                                    index: draft.stages[si - 1].steps.length,
                                  },
                                ),
                          )
                        }
                      >
                        <ArrowUp size={16} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Move ${s.title} down`}
                        disabled={
                          si === draft.stages.length - 1 &&
                          i === st.steps.length - 1
                        }
                        onClick={() =>
                          change(
                            i < st.steps.length - 1
                              ? moveStep(
                                  draft,
                                  { stage: si, index: i },
                                  { stage: si, index: i + 1 },
                                )
                              : moveStep(
                                  draft,
                                  { stage: si, index: i },
                                  { stage: si + 1, index: 0 },
                                ),
                          )
                        }
                      >
                        <ArrowDown size={16} aria-hidden="true" />
                      </button>
                      <select
                        aria-label={`Move ${s.title} to stage`}
                        value={si}
                        onChange={(e) => {
                          const to = Number(e.target.value);
                          change(
                            moveStep(
                              draft,
                              { stage: si, index: i },
                              {
                                stage: to,
                                index: draft.stages[to].steps.length,
                              },
                            ),
                          );
                        }}
                      >
                        {draft.stages.map((x, k) => (
                          <option key={x.id} value={k}>
                            Stage {k + 1}
                          </option>
                        ))}
                      </select>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove ${s.title}`}
                        onClick={() => change(removeStep(draft, s.id))}
                      >
                        <Trash2 size={16} aria-hidden="true" />
                      </button>
                    </span>
                  )}
                </li>
              ))}
            </ol>
            {canEdit && (
              <button
                type="button"
                onClick={() =>
                  setEditing({
                    stage: si,
                    step: {
                      id: newID(draft, "step"),
                      type: "manual",
                      title: "",
                    },
                  })
                }
              >
                <Plus size={16} aria-hidden="true" /> Add Step
              </button>
            )}
          </Panel>
        ))}
        {canEdit && (
          <button
            type="button"
            onClick={() =>
              change({
                ...draft,
                stages: [
                  ...draft.stages,
                  {
                    id: newID(draft, "stage"),
                    name: `Stage ${draft.stages.length + 1}`,
                    steps: [],
                  },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Stage
          </button>
        )}
      </div>
      {canEdit && (
        <label className="check">
          <input
            type="checkbox"
            checked={!!draft.parallelRuns}
            onChange={(e) =>
              change({ ...draft, parallelRuns: e.target.checked || undefined })
            }
          />{" "}
          Allow Parallel Runs
          <small className="help-text">
            By default a plan has one active run at a time.
          </small>
        </label>
      )}
      <Variables draft={draft} canEdit={canEdit} onChange={change} />
      <Documentation draft={draft} canEdit={canEdit} onChange={change} />
      <DryRun plan={plan} draft={draft} dirty={dirty} />
      <Suggestions
        plan={plan}
        draft={draft}
        dirty={dirty}
        canEdit={canEdit}
        onApply={change}
      />
      <Versions plan={plan} />
      {editing && (
        <StepEditor
          step={editing.step}
          stage={editing.stage}
          draft={draft}
          plan={plan}
          catalog={catalog}
          onClose={() => setEditing(null)}
          onSave={(s) => {
            const exists = draft.stages.some((st) =>
              st.steps.some((x) => x.id === s.id),
            );
            change({
              ...draft,
              stages: draft.stages.map((st, i) => ({
                ...st,
                steps: exists
                  ? st.steps.map((x) => (x.id === s.id ? s : x))
                  : i === editing.stage
                    ? [...st.steps, s]
                    : st.steps,
              })),
            });
            setEditing(null);
          }}
        />
      )}
      {starting && (
        <StartRun
          planID={plan.id}
          planName={plan.name}
          onClose={() => setStarting(false)}
        />
      )}
      {drilling && (
        <StartDrill
          planID={plan.id}
          planName={plan.name}
          onClose={() => setDrilling(false)}
        />
      )}
      {publishing && (
        <PublishDialog
          plan={plan}
          onClose={() => setPublishing(false)}
          onDone={(text) => {
            setPublishing(false);
            setNotice(text);
            void load();
          }}
        />
      )}
    </>
  );
}

function StepSummary({
  plan,
  catalog,
  draft,
  step: s,
}: {
  plan: Plan;
  catalog: Catalog | null;
  draft: Definition;
  step: Step;
}) {
  const parts: string[] = [];
  if (s.service)
    parts.push(
      "Service: " + refName(plan.refs, catalog?.services, "service", s.service),
    );
  if (s.target)
    parts.push(
      "Server: " + refName(plan.refs, catalog?.servers, "server", s.target),
    );
  if (s.item) {
    const list = catalog
      ? {
          action: catalog.actions,
          procedure: catalog.procedures,
          flow: catalog.flows,
          runbook: catalog.runbooks,
        }[s.type as "action"]
      : undefined;
    parts.push(
      stepTypeLabels[s.type] +
        ": " +
        refName(plan.refs, list, itemKind(s.type), s.item),
    );
  }
  if (s.monitor)
    parts.push(
      "Monitor: " +
        refName(plan.refs, catalog?.monitors, "uptime-monitor", s.monitor),
    );
  if (s.backup)
    parts.push(
      "Backup: " +
        refName(plan.refs, catalog?.policies, "backup-policy", s.backup),
    );
  if (s.credential)
    parts.push(
      "Credential: " +
        refName(plan.refs, catalog?.credentials, "credential", s.credential),
    );
  if (s.type === "wait") parts.push(`${s.minutes} min`);
  if (s.dependsOn?.length)
    parts.push(
      "Waits for " + s.dependsOn.map((d) => stepTitle(draft, d)).join(", "),
    );
  if (s.optional) parts.push("Optional");
  if (s.owner) parts.push("Owner: " + s.owner);
  if (s.retries) parts.push(`Retries ${s.retries}`);
  if (s.when) parts.push("Runs when " + s.when);
  if (isDestructive(s)) parts.push("Destructive");
  return parts.length ? (
    <div className="muted recovery-wrap">{parts.join(" · ")}</div>
  ) : null;
}

function RefSelect({
  label,
  value,
  list,
  plan,
  kind,
  onChange,
  required,
  hint,
}: {
  label: string;
  value: string | undefined;
  list: CatalogEntry[] | undefined;
  plan: Plan;
  kind: string;
  onChange: (v: string) => void;
  required?: boolean;
  hint?: string;
}) {
  // What the step refers to now stays a choice even when it is not the
  // person's to use; they may keep it but not pick it anew.
  const options = [...(list ?? [])];
  if (value && !options.some((o) => o.id === value)) {
    options.unshift({
      id: value,
      name: refName(plan.refs, undefined, kind, value) + " (kept)",
    });
  }
  return (
    <Field label={label} required={required} hint={hint}>
      <select value={value ?? ""} onChange={(e) => onChange(e.target.value)}>
        <option value="">{required ? "Pick One" : "None"}</option>
        {options.map((o) => (
          <option key={o.id} value={o.id}>
            {o.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

function StepEditor({
  step,
  stage,
  draft,
  plan,
  catalog,
  onClose,
  onSave,
}: {
  step: Step;
  stage: number;
  draft: Definition;
  plan: Plan;
  catalog: Catalog | null;
  onClose: () => void;
  onSave: (s: Step) => void;
}) {
  const [s, setS] = useState<Step>({
    ...step,
    arguments: { ...(step.arguments ?? {}) },
  });
  const f = stepFields[s.type];
  const set = (patch: Partial<Step>) => setS({ ...s, ...patch });
  // A Proxmox backup verification names a cluster and guest, not a Server
  // or backup policy.
  const proxmoxProbe = s.type === "verify" && s.probe === "proxmox-backup";
  const probes = (
    catalog?.probes ?? (Object.keys(probeLabels) as Probe[])
  ).filter(Boolean);
  const problems = stepProblems(s);
  // A new step can wait for the steps of its stage and the earlier ones.
  const candidates = draft.stages.some((st) =>
    st.steps.some((x) => x.id === s.id),
  )
    ? waitCandidates(draft, s.id)
    : draft.stages.slice(0, stage + 1).flatMap((st) => st.steps);
  const items = catalog
    ? (
        {
          action: catalog.actions,
          procedure: catalog.procedures,
          flow: catalog.flows,
          runbook: catalog.runbooks,
        } as Record<string, CatalogEntry[]>
      )[s.type]
    : undefined;
  const defined = new Set(draft.variables.map((v) => v.name.toLowerCase()));
  const unknown = variablesIn(s).filter((v) => !defined.has(v.toLowerCase()));
  const args = Object.entries(s.arguments ?? {});
  return (
    <Modal
      title={step.title ? `Edit ${step.title}` : "Add Step"}
      onClose={onClose}
      medium
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (problems.length === 0) onSave(cleanStep(s));
        }}
      >
        <Field label="Type">
          <select
            value={s.type}
            onChange={(e) =>
              set({ type: e.target.value as StepType, item: "" })
            }
          >
            {(
              catalog?.stepTypes ?? (Object.keys(stepTypeLabels) as StepType[])
            ).map((t) => (
              <option key={t} value={t}>
                {stepTypeLabels[t]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Title" required>
          <input
            maxLength={200}
            value={s.title}
            onChange={(e) => set({ title: e.target.value })}
          />
        </Field>
        {s.type === "verify" && (
          <Field
            label="Verifies"
            required
            hint={s.probe ? probeHelp[s.probe] : undefined}
            keepHint
          >
            <select
              value={s.probe ?? ""}
              onChange={(e) => set({ probe: e.target.value as Probe })}
            >
              <option value="">Choose</option>
              {probes.map((p) => (
                <option key={p} value={p}>
                  {probeLabels[p]}
                </option>
              ))}
            </select>
          </Field>
        )}
        {proxmoxProbe && (
          <>
            <RefSelect
              label="Proxmox Cluster"
              value={s.cluster}
              list={catalog?.proxmoxClusters}
              plan={plan}
              kind="proxmox-cluster"
              required
              hint="Only administrators verify Proxmox backups. The cluster needs a storage for restore drills."
              onChange={(v) => set({ cluster: v })}
            />
            <Field label="Guest ID" required>
              <input
                type="number"
                inputMode="numeric"
                min={100}
                max={999999999}
                value={s.vmid ?? ""}
                onChange={(e) =>
                  set({
                    vmid: e.target.value ? Number(e.target.value) : undefined,
                  })
                }
              />
            </Field>
          </>
        )}
        {f.includes("service") && (
          <RefSelect
            label="Service"
            value={s.service}
            list={catalog?.services}
            plan={plan}
            kind="service"
            onChange={(v) => set({ service: v })}
          />
        )}
        {f.includes("target") && !proxmoxProbe && (
          <RefSelect
            label={
              s.type === "verify" ? "Restore Test Server" : "Target Server"
            }
            value={s.target}
            list={catalog?.servers}
            plan={plan}
            kind="server"
            required={s.type === "restore" || verifyRestores(s)}
            onChange={(v) => set({ target: v })}
          />
        )}
        {f.includes("monitor") && (
          <RefSelect
            label="Uptime Monitor"
            value={s.monitor}
            list={catalog?.monitors}
            plan={plan}
            kind="uptime-monitor"
            hint="Runs this monitor's check once and passes when it does. A monitor with a browser leaves a picture of the page as evidence."
            onChange={(v) => set({ monitor: v })}
          />
        )}
        {f.includes("item") && (
          <RefSelect
            label={stepTypeLabels[s.type]}
            value={s.item}
            list={items}
            plan={plan}
            kind={itemKind(s.type)}
            required
            onChange={(v) => set({ item: v })}
          />
        )}
        {f.includes("backup") && !proxmoxProbe && (
          <RefSelect
            label="Backup Policy"
            value={s.backup}
            list={catalog?.policies}
            plan={plan}
            kind="backup-policy"
            required
            onChange={(v) => set({ backup: v })}
          />
        )}
        {s.type === "verify" && !proxmoxProbe && (
          <Field
            label="Database Path"
            required
            hint="Where the database is in the backup, such as /srv/app/app.db. Only this path is restored, into a temporary directory that the test removes."
          >
            <input
              maxLength={1000}
              value={s.path ?? ""}
              onChange={(e) => set({ path: e.target.value })}
            />
          </Field>
        )}
        {f.includes("credential") && (
          <RefSelect
            label="Credential"
            value={s.credential}
            list={catalog?.credentials}
            plan={plan}
            kind="credential"
            hint="Steps hold the Credential, never its value."
            onChange={(v) => set({ credential: v })}
          />
        )}
        {f.includes("arguments") && (
          <fieldset className="recovery-choice">
            <legend>Arguments</legend>
            {args.map(([k, v], i) => (
              <div key={i} className="recovery-arg">
                <input
                  aria-label={`Argument ${i + 1} name`}
                  value={k}
                  maxLength={100}
                  onChange={(e) => {
                    const next = [...args];
                    next[i] = [e.target.value, v];
                    set({ arguments: Object.fromEntries(next) });
                  }}
                />
                <input
                  aria-label={`Argument ${i + 1} value`}
                  value={v}
                  maxLength={2000}
                  onChange={(e) => {
                    const next = [...args];
                    next[i] = [k, e.target.value];
                    set({ arguments: Object.fromEntries(next) });
                  }}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove argument ${i + 1}`}
                  onClick={() =>
                    set({
                      arguments: Object.fromEntries(
                        args.filter((_, j) => j !== i),
                      ),
                    })
                  }
                >
                  <Trash2 size={16} aria-hidden="true" />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                set({
                  arguments: {
                    ...(s.arguments ?? {}),
                    [`name${args.length + 1}`]: "",
                  },
                })
              }
            >
              <Plus size={16} aria-hidden="true" /> Add Argument
            </button>
            <small className="help-text">
              Use {"{{vars.name}}"} for a plan variable. Secrets belong in a
              Credential.
            </small>
          </fieldset>
        )}
        {f.includes("provider") && <TrafficFields step={s} onChange={set} />}
        {s.type !== "wait" && !switchesTraffic(s.type) && (
          <Field
            label={s.type === "notify" ? "Message" : "Instructions"}
            required={["manual", "approval", "notify"].includes(s.type)}
          >
            <textarea
              maxLength={10000}
              rows={4}
              value={s.instructions ?? ""}
              onChange={(e) => set({ instructions: e.target.value })}
            />
          </Field>
        )}
        {s.type === "wait" && (
          <Field label="Minutes" required>
            <input
              type="number"
              min={1}
              max={1440}
              value={s.minutes ?? 5}
              onChange={(e) => set({ minutes: Number(e.target.value) })}
            />
          </Field>
        )}
        <Field
          label="Timeout Minutes"
          hint="How long the step may take when the plan runs. Empty is none."
        >
          <input
            type="number"
            min={0}
            max={10080}
            value={s.timeoutMinutes ?? ""}
            onChange={(e) =>
              set({
                timeoutMinutes: e.target.value
                  ? Number(e.target.value)
                  : undefined,
              })
            }
          />
        </Field>
        {candidates.length > 0 && (
          <fieldset className="recovery-choice">
            <legend>Waits For</legend>
            {candidates.map((c) => (
              <label key={c.id} className="check">
                <input
                  type="checkbox"
                  checked={s.dependsOn?.includes(c.id) ?? false}
                  onChange={(e) => {
                    const deps = new Set(s.dependsOn ?? []);
                    if (e.target.checked) deps.add(c.id);
                    else deps.delete(c.id);
                    set({ dependsOn: [...deps].sort() });
                  }}
                />{" "}
                {c.title}
              </label>
            ))}
          </fieldset>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={!!s.optional}
            onChange={(e) => set({ optional: e.target.checked })}
          />{" "}
          Optional
          <small className="help-text">
            A failure of this step does not stop the plan.
          </small>
        </label>
        <Field
          label="Owner"
          hint="User name of the person who does or answers this step and is told when it waits. Empty takes the stage's owner."
        >
          <input
            maxLength={100}
            autoComplete="off"
            value={s.owner ?? ""}
            onChange={(e) => set({ owner: e.target.value })}
          />
        </Field>
        {retryable.includes(s.type) && (
          <Field
            label="Retries"
            hint="How many more times a failed step is tried, 0 to 5."
          >
            <input
              type="number"
              min={0}
              max={5}
              value={s.retries ?? 0}
              onChange={(e) => set({ retries: Number(e.target.value) })}
            />
          </Field>
        )}
        <Field
          label="Runs When"
          hint="Empty runs it when what it waits for succeeded. Use always, failed, or a test such as vars.site == b."
        >
          <input
            maxLength={250}
            autoComplete="off"
            value={s.when ?? ""}
            onChange={(e) => set({ when: e.target.value })}
          />
        </Field>
        {s.type === "restore" && (
          <fieldset className="recovery-choice">
            <legend>Restore Mode</legend>
            <label className="check">
              <input
                type="radio"
                name="restore-mode"
                checked={s.restoreMode !== "replace"}
                onChange={() => set({ restoreMode: "" })}
              />{" "}
              Next to the original
              <small className="help-text">
                Restores into a new directory; nothing is overwritten.
              </small>
            </label>
            <label className="check">
              <input
                type="radio"
                name="restore-mode"
                checked={s.restoreMode === "replace"}
                onChange={() => set({ restoreMode: "replace" })}
              />{" "}
              Replace the original
              <small className="help-text">
                Takes a safety backup first, then overwrites the original files.
                Starting the run needs the plan name typed and a recent sign-in.
              </small>
            </label>
          </fieldset>
        )}
        {mayBeDestructive.includes(s.type) && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!s.destructive}
              onChange={(e) => set({ destructive: e.target.checked })}
            />{" "}
            Destructive
            <small className="help-text">
              It overwrites or removes something that cannot be undone.
            </small>
          </label>
        )}
        {isDestructive(s) && (
          <Field
            label="What It Replaces"
            hint="Shown to whoever starts the run before they confirm."
          >
            <input
              maxLength={500}
              value={s.replaces ?? ""}
              onChange={(e) => set({ replaces: e.target.value })}
            />
          </Field>
        )}
        {[
          ...problems,
          ...unknown.map((v) => `Variable ${v} is not defined in the plan.`),
        ].length > 0 && (
          <ul className="notice warning plain-list" role="status">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
            {unknown.map((v) => (
              <li key={v}>Variable {v} is not defined in the plan.</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={problems.length > 0}
          >
            Keep Step
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Documentation links a plan to its pages in the Docs workspace or on the
// web; runs and the quarterly report show them.
function Documentation({
  draft,
  canEdit,
  onChange,
}: {
  draft: Definition;
  canEdit: boolean;
  onChange: (d: Definition) => void;
}) {
  const docs = draft.docs ?? [];
  const set = (list: DocLink[]) =>
    onChange({ ...draft, docs: list.length ? list : undefined });
  return (
    <Panel title="Documentation" meta={`${docs.length} of 10 pages`}>
      <p className="help-text">
        Link the pages that explain this plan: a Docs page as
        #docs/space/page.md, or an https address.
      </p>
      {docs.length === 0 && !canEdit && (
        <p className="muted">No documentation linked.</p>
      )}
      <ul className="plain-list recovery-docs">
        {docs.map((d, i) => (
          <li key={i}>
            {canEdit ? (
              <div className="recovery-doc-row">
                <input
                  aria-label={`Page ${i + 1} title`}
                  placeholder="Title"
                  maxLength={120}
                  value={d.title}
                  onChange={(e) =>
                    set(
                      docs.map((x, k) =>
                        k === i ? { ...x, title: e.target.value } : x,
                      ),
                    )
                  }
                />
                <input
                  aria-label={`Page ${i + 1} link`}
                  aria-invalid={d.link !== "" && !docLinkValid(d.link)}
                  placeholder="#docs/space/page.md"
                  maxLength={500}
                  value={d.link}
                  onChange={(e) =>
                    set(
                      docs.map((x, k) =>
                        k === i ? { ...x, link: e.target.value } : x,
                      ),
                    )
                  }
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove page ${i + 1}`}
                  onClick={() => set(docs.filter((_, k) => k !== i))}
                >
                  <Trash2 size={16} aria-hidden="true" />
                </button>
              </div>
            ) : (
              <a
                href={d.link}
                {...(d.link.startsWith("https://")
                  ? { target: "_blank", rel: "noreferrer" }
                  : {})}
              >
                {d.title}
              </a>
            )}
          </li>
        ))}
      </ul>
      {canEdit && docs.length < 10 && (
        <button
          type="button"
          onClick={() => set([...docs, { title: "", link: "" }])}
        >
          <Plus size={16} aria-hidden="true" /> Add Page
        </button>
      )}
    </Panel>
  );
}
function Variables({
  draft,
  canEdit,
  onChange,
}: {
  draft: Definition;
  canEdit: boolean;
  onChange: (d: Definition) => void;
}) {
  const setVar = (i: number, patch: Partial<Definition["variables"][number]>) =>
    onChange({
      ...draft,
      variables: draft.variables.map((v, k) =>
        k === i ? { ...v, ...patch } : v,
      ),
    });
  const setEnv = (
    i: number,
    patch: Partial<Definition["environments"][number]>,
  ) =>
    onChange({
      ...draft,
      environments: draft.environments.map((v, k) =>
        k === i ? { ...v, ...patch } : v,
      ),
    });
  return (
    <Panel
      title="Variables and Environments"
      meta={`${draft.variables.length} variables, ${draft.environments.length} environments`}
    >
      <p className="help-text">
        Steps use a variable as {"{{vars.name}}"}. An environment overrides
        values; empty keeps the default. Never put secrets here.
      </p>
      {draft.variables.length === 0 && !canEdit && (
        <p className="muted">No variables.</p>
      )}
      {(draft.variables.length > 0 || canEdit) && (
        <div className="table-scroll">
          <table aria-label="Variables">
            <thead>
              <tr>
                <th>Name</th>
                <th>Default</th>
                {draft.environments.map((e, i) => (
                  <th key={i}>
                    {e.name.toUpperCase() || `ENVIRONMENT ${i + 1}`}
                  </th>
                ))}
                {canEdit && <th aria-label="Actions" />}
              </tr>
            </thead>
            <tbody>
              {draft.variables.map((v, i) => (
                <tr key={i}>
                  <td>
                    {canEdit ? (
                      <input
                        aria-label={`Variable ${i + 1} name`}
                        maxLength={40}
                        value={v.name}
                        onChange={(e) => setVar(i, { name: e.target.value })}
                      />
                    ) : (
                      v.name
                    )}
                  </td>
                  <td>
                    {canEdit ? (
                      <input
                        aria-label={`${v.name || "Variable"} default`}
                        maxLength={2000}
                        value={v.value}
                        onChange={(e) => setVar(i, { value: e.target.value })}
                      />
                    ) : (
                      v.value || <span className="muted">Empty</span>
                    )}
                  </td>
                  {draft.environments.map((env, k) => (
                    <td key={k}>
                      {canEdit ? (
                        <input
                          aria-label={`${v.name || "Variable"} in ${env.name || "environment"}`}
                          maxLength={2000}
                          value={env.values[v.name] ?? ""}
                          onChange={(e) => {
                            const values = { ...env.values };
                            if (e.target.value === "") delete values[v.name];
                            else values[v.name] = e.target.value;
                            setEnv(k, { values });
                          }}
                        />
                      ) : (
                        (env.values[v.name] ?? (
                          <span className="muted">Default</span>
                        ))
                      )}
                    </td>
                  ))}
                  {canEdit && (
                    <td>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove variable ${v.name}`}
                        onClick={() =>
                          onChange({
                            ...draft,
                            variables: draft.variables.filter(
                              (_, k) => k !== i,
                            ),
                            environments: draft.environments.map((e) => {
                              const values = { ...e.values };
                              delete values[v.name];
                              return { ...e, values };
                            }),
                          })
                        }
                      >
                        <Trash2 size={16} aria-hidden="true" />
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {canEdit && (
        <div className="toolbar">
          <button
            type="button"
            onClick={() =>
              onChange({
                ...draft,
                variables: [
                  ...draft.variables,
                  { name: `var${draft.variables.length + 1}`, value: "" },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Variable
          </button>
          <button
            type="button"
            onClick={() =>
              onChange({
                ...draft,
                environments: [
                  ...draft.environments,
                  {
                    name: `Environment ${draft.environments.length + 1}`,
                    values: {},
                  },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Environment
          </button>
        </div>
      )}
      {canEdit && draft.environments.length > 0 && (
        <ul className="plain-list recovery-envs">
          {draft.environments.map((e, i) => (
            <li key={i}>
              <Field label={`Environment ${i + 1} Name`}>
                <input
                  maxLength={60}
                  value={e.name}
                  onChange={(ev) => setEnv(i, { name: ev.target.value })}
                />
              </Field>
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove environment ${e.name}`}
                onClick={() =>
                  onChange({
                    ...draft,
                    environments: draft.environments.filter((_, k) => k !== i),
                  })
                }
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function DryRun({
  plan,
  draft,
  dirty,
}: {
  plan: Plan;
  draft: Definition;
  dirty: boolean;
}) {
  const [env, setEnv] = useState(""),
    [result, setResult] = useState<Validation | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    setBusy(true);
    try {
      setResult(
        await api<Validation>(
          `/recovery/plans/${encodeURIComponent(plan.id)}/validate`,
          "POST",
          { environment: env, version: plan.pending ? "pending" : "draft" },
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Dry Run"
      meta={
        result
          ? `${result.errors} errors, ${result.warnings} warnings`
          : undefined
      }
    >
      <ErrorBox error={error} />
      <div className="toolbar">
        <Field label="Environment">
          <select value={env} onChange={(e) => setEnv(e.target.value)}>
            <option value="">Default Values</option>
            {draft.environments.map((e) => (
              <option key={e.name} value={e.name}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <button type="button" disabled={busy} onClick={() => void run()}>
          Run Dry Run
        </button>
      </div>
      {dirty && (
        <p className="help-text">The dry run checks the saved draft.</p>
      )}
      {result &&
        (result.issues.length === 0 ? (
          <Status tone="good">
            No problems found in {result.steps} steps.
          </Status>
        ) : (
          <ul className="plain-list recovery-issues">
            {result.issues.map((i, k) => (
              <li key={k}>
                <Status tone={issueTone(i)}>
                  {i.level === "error" ? "Error" : "Warning"}
                </Status>{" "}
                {i.step && <strong>{stepTitle(draft, i.step)}: </strong>}
                {i.message}
              </li>
            ))}
          </ul>
        ))}
    </Panel>
  );
}

function Suggestions({
  plan,
  draft,
  dirty,
  canEdit,
  onApply,
}: {
  plan: Plan;
  draft: Definition;
  dirty: boolean;
  canEdit: boolean;
  onApply: (d: Definition) => void;
}) {
  const [list, setList] = useState<Suggestion[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ suggestions: Suggestion[] }>(
      `/recovery/plans/${encodeURIComponent(plan.id)}/suggestions`,
    )
      .then((r) => setList(r.suggestions))
      .catch((e) => setError(message(e)));
  }, [plan.id, plan.version]);
  const open = useMemo(
    () =>
      (list ?? []).filter(
        (sg) =>
          !(
            draft.stages.flatMap((st) => st.steps).find((s) => s.id === sg.step)
              ?.dependsOn ?? []
          ).includes(sg.after),
      ),
    [list, draft],
  );
  if (!error && open.length === 0) return null;
  return (
    <Panel title="Suggested Order" meta={`${open.length}`}>
      <ErrorBox error={error} />
      <p className="help-text">
        From the service map: a service should come back after what it depends
        on.
      </p>
      {dirty && (
        <p className="help-text">Suggestions are for the saved draft.</p>
      )}
      <ul className="plain-list recovery-issues">
        {open.map((sg) => {
          const allowed = applySuggestion(draft, sg) !== draft;
          return (
            <li key={sg.step + sg.after}>
              <strong>{stepTitle(draft, sg.step)}</strong> waits for{" "}
              <strong>{stepTitle(draft, sg.after)}</strong>
              <div className="muted">{sg.reason}</div>
              {canEdit && allowed && (
                <button
                  type="button"
                  onClick={() => onApply(applySuggestion(draft, sg))}
                >
                  Apply
                </button>
              )}
            </li>
          );
        })}
      </ul>
    </Panel>
  );
}

function Versions({ plan }: { plan: Plan }) {
  const [list, setList] = useState<VersionInfo[] | null>(null),
    [from, setFrom] = useState(""),
    [changes, setChanges] = useState<Change[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ versions: VersionInfo[] }>(
      `/recovery/plans/${encodeURIComponent(plan.id)}/versions`,
    )
      .then((r) => {
        setList(r.versions);
        setFrom(r.versions[0] ? String(r.versions[0].version) : "");
      })
      .catch((e) => setError(message(e)));
  }, [plan.id, plan.version]);
  async function compare() {
    try {
      const to = plan.pending ? "pending" : "draft";
      const r = await api<{ changes: Change[] }>(
        `/recovery/plans/${encodeURIComponent(plan.id)}/diff?from=${encodeURIComponent(from)}&to=${to}`,
      );
      setChanges(r.changes);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Versions"
      meta={list ? `${list.length} published` : undefined}
    >
      <ErrorBox error={error} />
      {list && list.length === 0 && <p className="muted">Not published yet.</p>}
      {list && list.length > 0 && (
        <>
          <div className="table-scroll">
            <table aria-label="Published versions">
              <thead>
                <tr>
                  <th className="numeric">Version</th>
                  <th>Note</th>
                  <th>Published</th>
                  <th>Approved By</th>
                </tr>
              </thead>
              <tbody>
                {list.map((v) => (
                  <tr key={v.version}>
                    <td className="numeric">{v.version}</td>
                    <td className="recovery-wrap">
                      {v.changeNote || <span className="muted">None</span>}
                    </td>
                    <td>
                      {formatDateTime(v.publishedAt)}
                      <div className="muted">{v.publishedBy}</div>
                    </td>
                    <td>
                      {v.approvedBy || (
                        <span className="muted">No approval asked</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="toolbar">
            <Field label="Compare Version">
              <select value={from} onChange={(e) => setFrom(e.target.value)}>
                {list.map((v) => (
                  <option key={v.version} value={v.version}>
                    Version {v.version}
                  </option>
                ))}
              </select>
            </Field>
            <button type="button" onClick={() => void compare()}>
              <GitCompare size={16} aria-hidden="true" />{" "}
              {plan.pending
                ? "Compare with Waiting Version"
                : "Compare with Draft"}
            </button>
          </div>
          {changes &&
            (changes.length === 0 ? (
              <p className="muted">No changes.</p>
            ) : (
              <ul className="plain-list recovery-issues">
                {changes.map((c, i) => (
                  <li key={i}>
                    {changeText(c)}
                    {c.values && c.values.length > 0 && (
                      <dl className="recovery-values">
                        {c.values.map((v) => (
                          <div key={v.field}>
                            <dt>{v.field}</dt>
                            <dd>
                              <span className="muted">Before:</span>{" "}
                              {v.before || <span className="muted">None</span>}
                            </dd>
                            <dd>
                              <span className="muted">After:</span>{" "}
                              {v.after || <span className="muted">None</span>}
                            </dd>
                          </div>
                        ))}
                      </dl>
                    )}
                  </li>
                ))}
              </ul>
            ))}
        </>
      )}
    </Panel>
  );
}

function PublishDialog({
  plan,
  onClose,
  onDone,
}: {
  plan: Plan;
  onClose: () => void;
  onDone: (text: string) => void;
}) {
  const [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function publish() {
    setBusy(true);
    try {
      const r = await api<{ state: string; version?: number }>(
        `/recovery/plans/${encodeURIComponent(plan.id)}/publish`,
        "POST",
        {
          version: plan.version,
          changeNote: note,
        },
      );
      onDone(
        r.state === "pending"
          ? "Publishing waits for approval."
          : `Version ${r.version} published.`,
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`Publish Version ${plan.publishedVersion + 1}`}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void publish();
        }}
      >
        <ErrorBox error={error} />
        <p className="help-text">
          The dry run must find no errors in any environment. Where the settings
          ask for an Approval, the version waits for it.
        </p>
        <Field label="Change Note">
          <textarea
            maxLength={1000}
            rows={3}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <p className="muted">
          {stepCount(plan.draft)} steps in {plan.draft.stages.length} stages.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Publish
          </button>
        </div>
      </form>
    </Modal>
  );
}

type CutoverProviderView = {
  id: string;
  name: string;
  label: string;
  maintenance: boolean;
};
type CutoverRecordView = {
  id: string;
  type: string;
  name: string;
  content: string;
  ttl: number;
  outside: boolean;
};
type CutoverZoneView = {
  id: string;
  name: string;
  records: CutoverRecordView[];
};

// TrafficFields edits what a cutover or maintenance step changes: the
// provider, the records chosen from what it has now, and each record's new
// value and TTL (docs/RECOVERY.md#cutover).
function TrafficFields({
  step,
  onChange,
}: {
  step: Step;
  onChange: (patch: Partial<Step>) => void;
}) {
  const [providers, setProviders] = useState<CutoverProviderView[] | null>(
    null,
  );
  const [zones, setZones] = useState<CutoverZoneView[] | null>(null);
  const [filter, setFilter] = useState("");
  const [error, setError] = useState("");
  const [picking, setPicking] = useState(false);
  useEffect(() => {
    api<CutoverProviderView[]>("/recovery/cutover-providers")
      .then(setProviders)
      .catch((e) => setError(message(e)));
  }, []);
  const records = step.records ?? [];
  const provider = providers?.find((p) => p.id === step.provider);
  async function pick() {
    if (!step.provider) return;
    setPicking(true);
    setError("");
    try {
      setZones(
        await api<CutoverZoneView[]>(
          `/recovery/cutover-providers/${encodeURIComponent(step.provider)}/records`,
        ),
      );
    } catch (e) {
      setError(message(e));
      setPicking(false);
    }
  }
  const chosen = (zone: string, id: string) =>
    records.some((r) => r.zone === zone && r.id === id);
  function toggle(z: CutoverZoneView, r: CutoverRecordView) {
    onChange({
      records: chosen(z.id, r.id)
        ? records.filter((x) => !(x.zone === z.id && x.id === r.id))
        : [
            ...records,
            {
              zone: z.id,
              zoneName: z.name,
              id: r.id,
              type: r.type,
              name: r.name,
              to: "",
            },
          ],
    });
  }
  function setRecord(i: number, patch: Partial<RecordChange>) {
    onChange({
      records: records.map((r, j) => (j === i ? { ...r, ...patch } : r)),
    });
  }
  const q = filter.trim().toLowerCase();
  return (
    <fieldset className="recovery-choice">
      <legend>
        {step.type === "cutover" ? "Records to Switch" : "Maintenance Page"}
      </legend>
      <ErrorBox error={error} />
      {providers && providers.length === 0 && (
        <p className="notice warning" role="status">
          No plugin offers DNS or route cutover. Install and configure one that
          does, under Plugins.
        </p>
      )}
      <Field
        label="DNS or Route Provider"
        required
        hint="A configured connection of a plugin that switches traffic."
      >
        <select
          value={step.provider ?? ""}
          onChange={(e) => {
            setZones(null);
            setPicking(false);
            onChange({ provider: e.target.value, records: [] });
          }}
        >
          <option value="">Choose a Provider</option>
          {(providers ?? []).map((p) => (
            <option
              key={p.id}
              value={p.id}
              disabled={step.type === "maintenance" && !p.maintenance}
            >
              {p.name}
              {step.type === "maintenance" && !p.maintenance
                ? " (no maintenance page)"
                : ""}
            </option>
          ))}
        </select>
      </Field>
      {step.type === "maintenance" && (
        <Field label="Maintenance Page" required>
          <select
            value={step.maintenance || "on"}
            onChange={(e) =>
              onChange({ maintenance: e.target.value as "on" | "off" })
            }
          >
            <option value="on">Show It</option>
            <option value="off">Take It Away</option>
          </select>
        </Field>
      )}
      {records.length > 0 && (
        <div className="table-wrap">
          <table className="recovery-records">
            <caption className="sr-only">Chosen records</caption>
            <thead>
              <tr>
                <th scope="col">Record</th>
                {step.type === "cutover" && <th scope="col">New Value</th>}
                {step.type === "cutover" && <th scope="col">TTL Seconds</th>}
                <th scope="col">
                  <span className="sr-only">Remove</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {records.map((r, i) => (
                <tr key={r.zone + "/" + r.id}>
                  <td className="recovery-wrap">
                    <strong>{r.type}</strong> {r.name}
                    {r.zoneName && (
                      <span className="muted"> · {r.zoneName}</span>
                    )}
                  </td>
                  {step.type === "cutover" && (
                    <td>
                      <input
                        aria-label={`New value of ${r.name}`}
                        maxLength={2000}
                        value={r.to ?? ""}
                        onChange={(e) => setRecord(i, { to: e.target.value })}
                      />
                    </td>
                  )}
                  {step.type === "cutover" && (
                    <td>
                      <input
                        aria-label={`TTL of ${r.name}`}
                        type="number"
                        min={30}
                        max={86400}
                        placeholder="Keep"
                        value={r.ttl ?? ""}
                        onChange={(e) =>
                          setRecord(i, {
                            ttl: e.target.value
                              ? Number(e.target.value)
                              : undefined,
                          })
                        }
                      />
                    </td>
                  )}
                  <td>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove ${r.name}`}
                      onClick={() =>
                        onChange({
                          records: records.filter((_, j) => j !== i),
                        })
                      }
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {step.provider && !picking && (
        <button type="button" onClick={() => void pick()}>
          <Plus size={16} aria-hidden="true" /> Choose Records
        </button>
      )}
      {picking && !zones && !error && <LoadingPlaceholder label="Loading…" />}
      {picking && zones && (
        <div className="recovery-record-picker">
          <Field label="Find a Record">
            <input
              type="search"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </Field>
          {zones.map((z) => {
            const shown = z.records
              .filter(
                (r) =>
                  !q ||
                  r.name.toLowerCase().includes(q) ||
                  r.content.toLowerCase().includes(q),
              )
              .slice(0, 200);
            if (shown.length === 0) return null;
            return (
              <fieldset key={z.id} className="recovery-choice">
                <legend>{z.name}</legend>
                {shown.map((r) => (
                  <label key={r.id} className="check recovery-wrap">
                    <input
                      type="checkbox"
                      checked={chosen(z.id, r.id)}
                      onChange={() => toggle(z, r)}
                    />{" "}
                    <strong>{r.type}</strong> {r.name}{" "}
                    <span className="muted">
                      {r.content} · TTL {r.ttl}
                      {r.outside ? "" : " · not checked from outside"}
                    </span>
                  </label>
                ))}
              </fieldset>
            );
          })}
          <button type="button" onClick={() => setPicking(false)}>
            Done
          </button>
        </div>
      )}
      <small className="help-text">
        {step.type === "cutover"
          ? "The run saves each record's value when it starts, checks the change from outside before going on, and Revert puts the saved values back. New values may use {{vars.name}}."
          : "Shows or takes away the provider's maintenance page in front of these records."}
        {provider ? ` Provider: ${provider.name}.` : ""}
      </small>
    </fieldset>
  );
}
