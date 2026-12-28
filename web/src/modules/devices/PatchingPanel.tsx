import { useEffect, useState, type FormEvent } from "react";
import { ArrowDown, ArrowUp, Plus, X } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { poll } from "../../lib/poll";
import { targetTitle } from "../../lib/target";
import { pageHash } from "../../lib/workspaces";
import {
  patchStates,
  updatesText,
  type Group,
  type Named,
  type PatchOptions,
  type PatchPreview,
  type PatchRun,
  type PatchRunDetail,
  type PatchTarget,
} from "./model";

const running = (s: string) => s === "approval" || s === "active";

const State = ({ of }: { of: string }) => (
  <Badge tone={patchStates[of]?.tone}>{patchStates[of]?.label ?? of}</Badge>
);

// PatchingPanel updates groups of devices one after another: a run is
// reviewed first, waits for its approval and the groups' hours, and stops
// after failures.
export default function PatchingPanel() {
  const read = useList<PatchRun[]>("/devices/patch-runs");
  const [adding, setAdding] = useState(false),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  async function stop(r: PatchRun) {
    if (
      !(await confirmAction({
        title: targetTitle("Stop", { kind: "Patch Run", names: [r.name] }),
        body: "Devices that are being updated finish. The others are left as they are.",
        confirmLabel: "Stop Run",
        danger: true,
      }))
    )
      return;
    try {
      await api("/devices/patch-runs/" + r.id + "/stop", "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void read.retry();
  }
  return (
    <section className="panel" aria-label="Patch runs">
      <div className="panel-heading">
        <h2>Patch Runs</h2>
        <button onClick={() => setAdding(true)}>
          <Plus size={16} aria-hidden="true" />
          New Patch Run
        </button>
      </div>
      <HelpTip doc="devices" section="Patch Runs">
        A run updates one group after another, so the first group shows whether
        the updates are good.
      </HelpTip>
      <ErrorBox error={error} />
      {adding && (
        <NewRun
          onClose={() => setAdding(false)}
          onSaved={(id) => {
            setAdding(false);
            setOpen(id);
            void read.retry();
          }}
        />
      )}
      {open && (
        <RunDialog
          id={open}
          onClose={() => {
            setOpen("");
            void read.retry();
          }}
        />
      )}
      <ListState
        read={read}
        loading="Loading patch runs"
        empty={
          <Empty title="No Patch Runs Yet">
            Start with a small group. The others follow when it went well.
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Patch runs">
            <thead>
              <tr>
                <th>Run</th>
                <th>State</th>
                <th>Devices</th>
                <th>Started By</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {read.data?.map((r) => (
                <tr key={r.id}>
                  <td>
                    <strong>{r.name}</strong>
                    <small>
                      {r.options.securityOnly
                        ? "Security updates"
                        : "All updates"}
                    </small>
                  </td>
                  <td>
                    <State of={r.status} />
                    {r.message && <small>{r.message}</small>}
                  </td>
                  <td>{counted(r.counts)}</td>
                  <td>
                    {r.requestedBy}
                    <small>
                      <Ago at={r.createdAt} />
                    </small>
                  </td>
                  <td>
                    <ActionGroup
                      target={r.name}
                      main={[
                        { label: "Details", onSelect: () => setOpen(r.id) },
                      ]}
                      more={
                        running(r.status)
                          ? [
                              {
                                label: "Stop",
                                danger: true,
                                onSelect: () => void stop(r),
                              },
                            ]
                          : []
                      }
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </section>
  );
}

const counted = (counts: Record<string, number>) =>
  Object.keys(patchStates)
    .filter((s) => counts[s])
    .map((s) => `${counts[s]} ${patchStates[s].label.toLowerCase()}`)
    .join(", ") || "None";

function Targets({
  targets,
  review = false,
}: {
  targets: PatchTarget[];
  review?: boolean;
}) {
  return (
    <TableWrap>
      <table aria-label="Devices of this run">
        <thead>
          <tr>
            <th>Device</th>
            <th>Group</th>
            <th>{review ? "UPDATES WAITING" : "UPDATES"}</th>
            <th>State</th>
          </tr>
        </thead>
        <tbody>
          {targets.map((t) => (
            <tr key={t.deviceId}>
              <td>
                <strong>{t.name}</strong>
                {!t.online && <small>Away</small>}
              </td>
              <td>
                {t.stage + 1}. {t.group}
              </td>
              <td>{review ? updatesText(t) : t.packages || ""}</td>
              <td>
                {review && t.status === "pending" ? (
                  <Badge tone="good">Will Be Updated</Badge>
                ) : (
                  <State of={t.status} />
                )}
                {t.message && <small>{t.message}</small>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function RunDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const read = useList<PatchRunDetail>("/devices/patch-runs/" + id, {
    isEmpty: () => false,
  });
  const r = read.data;
  const on = !!r && running(r.status);
  useEffect(() => {
    if (on) return poll(() => void read.retry(), 5000);
  }, [on]);
  return (
    <Modal title={r?.name ?? "Patch Run"} onClose={onClose} wide>
      <ListState read={read} loading="Loading the run" empty={null}>
        {r && (
          <>
            <p role="status">
              <State of={r.status} /> {r.message}
            </p>
            {r.status === "approval" && (
              <p>
                Somebody else approves it in{" "}
                <a href={pageHash("Approvals")}>Approvals</a>.
              </p>
            )}
            <p className="muted">
              {on
                ? `Devices that are away have until ${formatDateTime(r.endsAt)}.`
                : r.finishedAt && `Finished ${formatDateTime(r.finishedAt)}.`}
              {r.options.override &&
                ` Outside the hours: ${r.options.override}`}
            </p>
            <Targets targets={r.targets} />
          </>
        )}
      </ListState>
    </Modal>
  );
}

const first: PatchOptions = {
  groupIds: [],
  securityOnly: true,
  restart: "if-required",
  procedureId: "",
  atOnce: 5,
  stopAfter: 1,
  days: 7,
  override: "",
};

function NewRun({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(""),
    [o, setOptions] = useState(first),
    [preview, setPreview] = useState<PatchPreview | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const groups = useList<Group[]>("/devices/groups");
  const procedures = useList<Named[]>("/procedures");
  const set = (p: Partial<PatchOptions>) => setOptions((x) => ({ ...x, ...p }));
  const groupName = (id: string) =>
    groups.data?.find((g) => g.id === id)?.name ?? id;
  const left = (groups.data ?? []).filter((g) => !o.groupIds.includes(g.id));
  const move = (i: number, by: number) => {
    const ids = [...o.groupIds];
    [ids[i], ids[i + by]] = [ids[i + by], ids[i]];
    set({ groupIds: ids });
  };
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const review = (e: FormEvent) => {
    e.preventDefault();
    void act(async () =>
      setPreview(
        await api<PatchPreview>("/devices/patch-runs/preview", "POST", o),
      ),
    );
  };
  const start = () =>
    void act(async () => {
      const run = await api<PatchRun>("/devices/patch-runs", "POST", {
        name: name.trim(),
        options: o,
        digest: preview!.digest,
      });
      onSaved(run.id);
    });
  if (preview) {
    const ready = preview.targets.filter((t) => t.status === "pending").length;
    return (
      <Modal title={"Review " + name} onClose={onClose} wide>
        <ErrorBox error={error} />
        <p>
          {ready} of {preview.targets.length} devices will be updated, group by
          group.{" "}
          {preview.approval
            ? "The run starts once somebody else approved it."
            : "The run starts now."}
        </p>
        <ol className="device-order">
          {preview.stages.map((s, i) => (
            <li key={s.groupId}>
              <span>
                {i + 1}. {s.name}
              </span>
              <span className="muted">
                {s.open
                  ? "Can be updated now"
                  : s.next
                    ? `Waits until ${formatDateTime(s.next)}`
                    : "Has no hours in which it can be updated"}
              </span>
            </li>
          ))}
        </ol>
        <Targets targets={preview.targets} review />
        <div className="button-row">
          <button
            className="primary"
            disabled={busy || !ready}
            onClick={() => start()}
          >
            {preview.approval ? "Ask for Approval" : "Start Patch Run"}
          </button>
          <button
            type="button"
            onClick={() => {
              setPreview(null);
              setError("");
            }}
          >
            Back
          </button>
        </div>
      </Modal>
    );
  }
  return (
    <Modal title="New Patch Run" onClose={onClose} medium>
      <form onSubmit={review}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            placeholder="May security updates"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <fieldset>
          <legend>Groups in Order</legend>
          <p className="muted">
            The next group starts when the one before it went well.
          </p>
          {o.groupIds.length > 0 && (
            <ol className="device-order">
              {o.groupIds.map((id, i) => (
                <li key={id}>
                  <span>
                    {i + 1}. {groupName(id)}
                  </span>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Move ${groupName(id)} Up`}
                    disabled={i === 0}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Move ${groupName(id)} Down`}
                    disabled={i === o.groupIds.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Leave Out ${groupName(id)}`}
                    onClick={() =>
                      set({ groupIds: o.groupIds.filter((x) => x !== id) })
                    }
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </li>
              ))}
            </ol>
          )}
          {left.length > 0 && (
            <select
              aria-label="Add a group"
              value=""
              onChange={(e) =>
                e.target.value &&
                set({ groupIds: [...o.groupIds, e.target.value] })
              }
            >
              <option value="">Add a Group</option>
              {left.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          )}
          {groups.data?.length === 0 && (
            <p className="muted">Make a group in Fleets first.</p>
          )}
        </fieldset>
        <Field label="Updates">
          <select
            value={o.securityOnly ? "security" : "all"}
            onChange={(e) =>
              set({ securityOnly: e.target.value === "security" })
            }
          >
            <option value="security">Security Updates</option>
            <option value="all">All Updates</option>
          </select>
        </Field>
        <Field label="Restart">
          <select
            value={o.restart}
            onChange={(e) =>
              set({ restart: e.target.value as PatchOptions["restart"] })
            }
          >
            <option value="if-required">When an Update Needs It</option>
            <option value="never">Never</option>
            <option value="always">Always</option>
          </select>
        </Field>
        <div className="form-grid">
          <Field label="Devices at Once">
            <input
              type="number"
              min={1}
              max={50}
              value={o.atOnce}
              onChange={(e) => set({ atOnce: Number(e.target.value) })}
            />
          </Field>
          <Field label="Stop After (Failures)">
            <input
              type="number"
              min={1}
              max={1000}
              value={o.stopAfter}
              onChange={(e) => set({ stopAfter: Number(e.target.value) })}
            />
          </Field>
          <Field label="Wait for Devices That Are Away (Days)">
            <input
              type="number"
              min={1}
              max={30}
              value={o.days}
              onChange={(e) => set({ days: Number(e.target.value) })}
            />
          </Field>
        </div>
        {!!procedures.data?.length && (
          <Field
            label="Procedure"
            hint="Runs around each device's update, such as steps before and checks after."
          >
            <select
              value={o.procedureId}
              onChange={(e) => set({ procedureId: e.target.value })}
            >
              <option value="">None</option>
              {procedures.data.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field
          label="Reason to Ignore the Hours"
          hint="Leave empty to update each group only in its hours."
        >
          <input
            maxLength={300}
            value={o.override}
            onChange={(e) => set({ override: e.target.value })}
          />
        </Field>
        <div className="button-row">
          <button
            className="primary"
            type="submit"
            disabled={busy || !o.groupIds.length}
          >
            {busy ? "Checking…" : "Review"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
