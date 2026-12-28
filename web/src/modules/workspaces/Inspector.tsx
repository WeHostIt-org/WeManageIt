import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import {
  ExternalLink,
  FolderInput,
  MoveRight,
  Tags,
  Trash2,
} from "lucide-react";
import { api, message, type Resource, type ResourcePage } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { DetailsEditor } from "../resources/Resources";
import ResultView from "../actions/ResultView";
import FlowGraph, { canonical } from "../flows/FlowGraph";
import type { StepRun } from "../flows/model";
import {
  canDevelop,
  canEdit,
  canManage,
  editors,
  kinds,
  stateTone,
  when,
  type Folder,
  type Item,
  type ItemDetail,
  type Workspace,
} from "./shared";

type Run = {
  id: string;
  state: string;
  output: string;
  label: string;
  result?: unknown;
  // steps are a Flow run's steps.
  steps?: StepRun[];
};

// Inspector shows an item as members see it: its definition and runs.
// Workspace admins file it in folders; administrators also edit its tags,
// open it in its editor, move it and delete it to the trash.
export default function Inspector({
  workspace,
  workspaces,
  item,
  folders,
  onClose,
  onChanged,
  onEdit,
}: {
  workspace: Workspace;
  workspaces: Workspace[];
  item: Item;
  folders: Folder[];
  onClose: () => void;
  onChanged: () => void;
  onEdit: (item: Item) => void;
}) {
  const [detail, setDetail] = useState<ItemDetail | null>(null),
    [run, setRun] = useState<Run | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [tags, setTags] = useState<Resource | null>(null),
    [destination, setDestination] = useState(""),
    [confirm, setConfirm] = useState<"delete" | "move" | null>(null);
  const base = `/workspaces/${workspace.id}`;
  async function load() {
    try {
      setDetail(await api<ItemDetail>(`${base}/items/${item.kind}/${item.id}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [item.id]);
  async function act(work: () => Promise<unknown>, close = false) {
    setBusy(true);
    try {
      await work();
      setError("");
      onChanged();
      if (close) onClose();
      else await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      setConfirm(null);
    }
  }
  async function openTags() {
    try {
      const page = await api<ResourcePage>(
        `/resources?kind=${item.kind}&q=${encodeURIComponent(item.name)}&limit=50`,
      );
      const found = page.items.find((r) => r.id === item.id);
      if (!found) throw new Error("This item's details are unavailable");
      setTags(found);
    } catch (e) {
      setError(message(e));
    }
  }
  const others = workspaces.filter((w) => w.id !== workspace.id);
  const d = detail;
  return (
    <Modal title={`${kinds[item.kind]}: ${item.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      <div className="inspector-meta">
        <Badge>{kinds[item.kind]}</Badge>
        {item.folder && <Badge>Folder: {item.folder}</Badge>}
        {item.tags.map((t) => (
          <Badge key={t}>#{t}</Badge>
        ))}
        <small className="muted">
          Modified {when(item.updatedAt)}
          {item.updatedBy && ` by ${item.updatedBy}`}
        </small>
      </div>
      {item.description && <p>{item.description}</p>}
      {!d ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <>
          {d.script !== undefined && (
            <>
              <h4>Script</h4>
              <pre className="code-view" aria-label="Script">
                {d.script}
              </pre>
              {d.arguments && Object.keys(d.arguments).length > 0 && (
                <>
                  <h4>Default Arguments</h4>
                  <pre className="code-view">
                    {JSON.stringify(d.arguments, null, 2)}
                  </pre>
                </>
              )}
            </>
          )}
          {d.stages && (
            <>
              <h4>Stages</h4>
              <ol className="stage-outline" aria-label="Stages">
                {d.stages.map((s, i) => (
                  <li key={i}>
                    <strong>{s.name}</strong>
                    <ul>
                      {s.steps.map((step, j) => (
                        <li key={j}>
                          <code>{step.action}</code>{" "}
                          {step.tags.length > 0
                            ? `on Servers tagged ${step.tags.join(", ")}`
                            : `on ${step.targets.length} target${step.targets.length === 1 ? "" : "s"}`}
                          {step.image && ` · ${step.image}`}
                        </li>
                      ))}
                    </ul>
                  </li>
                ))}
              </ol>
              {d.webhook && (
                <p className="muted small">Can also be started by webhook.</p>
              )}
            </>
          )}
          {d.flow && (
            <>
              <h4>Steps</h4>
              <FlowGraph
                flow={d.flow}
                edit={false}
                selected={[]}
                onSelect={() => undefined}
                runtimeLabel={(id) => id}
                runs={
                  run?.steps
                    ? run.steps.reduce<Record<string, StepRun[]>>((m, s) => {
                        (m[canonical(s.path)] ??= []).push(s);
                        return m;
                      }, {})
                    : undefined
                }
              />
            </>
          )}
          {d.graph && (
            <>
              <h4>Nodes</h4>
              <ol className="stage-outline" aria-label="Nodes">
                {(d.graph.nodes ?? []).map((n) => (
                  <li key={n.id}>
                    <strong>{n.name}</strong> <code>{n.type}</code>
                  </li>
                ))}
              </ol>
            </>
          )}
          {d.schedule && (
            <dl className="definition-list">
              <dt>Runs</dt>
              <dd>
                {d.schedule.flow
                  ? `Flow ${d.schedule.flow}`
                  : d.schedule.procedure}
              </dd>
              <dt>When</dt>
              <dd>
                <code>{d.schedule.expression}</code> ({d.schedule.timezone})
              </dd>
              <dt>Missed runs</dt>
              <dd>
                {d.schedule.missedPolicy === "once" ? "Run once" : "Skip"}
              </dd>
              <dt>Status</dt>
              <dd>
                {d.schedule.enabled
                  ? `Enabled · next ${when(d.schedule.nextRun)}`
                  : "Disabled"}
              </dd>
              <dt>Runs as</dt>
              <dd>{d.schedule.owner}</dd>
            </dl>
          )}
          <h4>Runs</h4>
          {d.runs.length === 0 ? (
            <p className="muted">No runs yet.</p>
          ) : (
            <TableWrap>
              <table aria-label="Runs">
                <thead>
                  <tr>
                    <th>When</th>
                    <th>State</th>
                    <th>By</th>
                    <th aria-label="Output" />
                  </tr>
                </thead>
                <tbody>
                  {d.runs.map((r) => (
                    <tr key={r.id}>
                      <td>{when(r.at)}</td>
                      <td>
                        <Badge tone={stateTone(r.state)}>{r.state}</Badge>
                      </td>
                      <td>{r.actor}</td>
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() =>
                            void api<Run>(`${base}/runs/${r.id}`)
                              .then(setRun)
                              .catch((e) => setError(message(e)))
                          }
                        >
                          View Output
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {run && (
            <section aria-label="Run output">
              <h4>
                {run.label} ·{" "}
                <Badge tone={stateTone(run.state)}>{run.state}</Badge>
              </h4>
              <pre className="code-view">{run.output || "No output."}</pre>
              {run.result !== undefined && <ResultView result={run.result} />}
            </section>
          )}
        </>
      )}
      {canManage(workspace) && (
        <Field label="Folder">
          <select
            value={item.folderId ?? ""}
            disabled={busy}
            onChange={(e) =>
              void act(() =>
                api(`${base}/items/${item.kind}/${item.id}/folder`, "PUT", {
                  folderId: e.target.value || null,
                }),
              )
            }
          >
            <option value="">No folder</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {canDevelop(workspace) && !canEdit(workspace) && (
        <div className="form-actions inspector-actions">
          <button type="button" onClick={() => onEdit(item)}>
            <ExternalLink size={16} />
            Open in {editors[item.kind]}
          </button>
        </div>
      )}
      {canEdit(workspace) && (
        <div className="form-actions inspector-actions">
          <button type="button" onClick={() => onEdit(item)}>
            <ExternalLink size={16} />
            Open in {editors[item.kind]}
          </button>
          <button type="button" onClick={() => void openTags()}>
            <Tags size={16} />
            Edit Tags
          </button>
          {others.length > 0 && item.kind !== "schedule" && (
            <button type="button" onClick={() => setConfirm("move")}>
              <MoveRight size={16} />
              Move
            </button>
          )}
          <button
            type="button"
            className="danger"
            disabled={!d}
            onClick={() => setConfirm("delete")}
          >
            <Trash2 size={16} />
            Delete
          </button>
        </div>
      )}
      {confirm === "move" && (
        <div className="panel inspector-confirm">
          <Field
            helpDoc="workspaces"
            label="Move to Workspace"
            hint={
              item.kind === "procedure" || item.kind === "flow"
                ? "Its Schedules move with it. Folders stay behind."
                : "Folders stay behind."
            }
          >
            <select
              value={destination}
              onChange={(e) => setDestination(e.target.value)}
            >
              <option value="">Choose a workspace</option>
              {others.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={!destination || busy}
              onClick={() =>
                void act(
                  () =>
                    api(`${base}/items/${item.kind}/${item.id}/move`, "POST", {
                      workspaceId: destination,
                    }),
                  true,
                )
              }
            >
              <FolderInput size={16} />
              Move
            </button>
          </div>
        </div>
      )}
      {confirm === "delete" && d && (
        <div className="panel inspector-confirm" role="alertdialog">
          <p>
            Move <strong>{item.name}</strong> to the trash? An administrator can
            restore it for {workspace.trashDays} days.
            {item.kind === "schedule" && " Its occurrence history is deleted."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(
                  () =>
                    api(`/${item.kind}s/${item.id}`, "DELETE", {
                      version: d.version,
                    }),
                  true,
                )
              }
            >
              Move to Trash
            </button>
          </div>
        </div>
      )}
      {tags && (
        <DetailsEditor
          resource={tags}
          onClose={() => setTags(null)}
          onSaved={() => {
            setTags(null);
            onChanged();
          }}
        />
      )}
    </Modal>
  );
}
