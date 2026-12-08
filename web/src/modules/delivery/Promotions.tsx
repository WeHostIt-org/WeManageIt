import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { ArrowRight, Plus, RefreshCw, Lock } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { useLive } from "../../lib/live";
import { DiffView, kindLabels } from "./Versions";
import { Ago, Status, type Tone } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Ref = { kind: string; name: string };
type Change = {
  kind: string;
  name: string;
  op: string;
  diff?: string;
  notes?: string[];
  error?: string;
};
type Test = {
  kind: string;
  name: string;
  state: string;
  runs?: { action: string; state: string; jobId: string }[];
};
type Review = {
  reviewer: string;
  approve: boolean;
  comment: string;
  at: string;
};
export type Promotion = {
  id: string;
  sourceId: string;
  sourceName: string;
  targetId: string | null;
  targetName: string;
  remoteId: string | null;
  items: Ref[];
  message: string;
  runAs: string;
  status: string;
  reviews: Review[];
  createdBy: string;
  createdAt: string;
  appliedAt: string | null;
  changes?: Change[];
  tests?: Test[];
  drift: string[];
  gates: string[];
  result?: Change[];
};
type Workspace = { id: string; name: string };
type Remote = {
  id: string;
  name: string;
  url: string;
  requireApprovals: number;
  requireCi: boolean;
};
type User = { id: string; username: string; role: string; status: string };

const statusTone: Record<string, string> = {
  open: "warn",
  applied: "good",
  failed: "bad",
  partial: "warn",
  closed: "neutral",
  applying: "warn",
};

// Stages keeps request, approval and application apart: an approval does
// not apply anything, and a partly applied promotion is not a success.
function Stages({ p }: { p: Promotion }) {
  const approved = p.reviews.filter((r) => r.approve).map((r) => r.reviewer),
    rejected = p.reviews.filter((r) => !r.approve).map((r) => r.reviewer);
  const applied: Record<string, [Tone, string]> = {
    open: ["neutral", "Not applied: approving does not apply it"],
    applying: ["neutral", "Applying now"],
    applied: ["good", "Applied"],
    partial: [
      "warn",
      "Partly applied: some items failed, so the target mixes old and new versions",
    ],
    failed: ["bad", "Failed: nothing was applied"],
    closed: ["neutral", "Closed without applying"],
  };
  const [tone, words] = applied[p.status] ?? ["unknown", p.status];
  return (
    <ol className="promotion-stages" aria-label="Promotion progress">
      <li>
        <Status tone="good">Requested</Status>
        <span>
          by {p.createdBy}, <Ago at={p.createdAt} />
        </span>
      </li>
      <li>
        {rejected.length > 0 ? (
          <Status tone="bad">Rejected by {rejected.join(", ")}</Status>
        ) : approved.length > 0 ? (
          <Status tone="good">Approved by {approved.join(", ")}</Status>
        ) : (
          <Status tone="neutral">No reviews yet</Status>
        )}
        {p.status === "open" && p.gates.length > 0 && (
          <span>
            {p.gates.length} thing{p.gates.length === 1 ? "" : "s"} still block
            {p.gates.length === 1 ? "s" : ""} it
          </span>
        )}
      </li>
      <li>
        <Status tone={tone}>{words}</Status>
        {p.appliedAt && (
          <span>
            <Ago at={p.appliedAt} />
          </span>
        )}
      </li>
      {(p.status === "applied" ||
        p.status === "partial" ||
        p.status === "failed") && (
        <li className="promotion-rollback">
          <Status tone="neutral">No automatic rollback</Status>
          <span>
            Redeploy earlier versions from Versions in {p.targetName}, or
            promote them again.
          </span>
        </li>
      )}
    </ol>
  );
}
const testTone = (s: string) =>
  s === "passed"
    ? "good"
    : s === "failed"
      ? "bad"
      : s === "none"
        ? "neutral"
        : "warn";

function Changes({ changes, tests }: { changes?: Change[]; tests?: Test[] }) {
  return (
    <div className="promotion-changes">
      {(changes ?? []).map((c) => {
        const t = tests?.find((x) => x.kind === c.kind && x.name === c.name);
        return (
          <details key={c.kind + "/" + c.name} className="panel">
            <summary>
              <span className="kind-tag">{c.op}</span>{" "}
              {kindLabels[c.kind] ?? c.kind} <strong>{c.name}</strong>
              {t && t.state !== "none" && (
                <>
                  {" "}
                  <Status tone={testTone(t.state) as Tone}>
                    Tests {t.state}
                  </Status>
                </>
              )}
              {c.error && <span className="error-text"> {c.error}</span>}
            </summary>
            {(c.notes ?? []).map((n) => (
              <p className="muted small" key={n}>
                {n}
              </p>
            ))}
            {t?.runs?.map((r) => (
              <p className="small" key={r.jobId}>
                Test {r.action}: {r.state}
              </p>
            ))}
            <DiffView text={c.diff ?? ""} label={"Changes to " + c.name} />
          </details>
        );
      })}
    </div>
  );
}

function PromotionDialog({
  id,
  me,
  onClose,
}: {
  id: string;
  me: string;
  onClose: () => void;
}) {
  const [p, setP] = useState<Promotion | null>(null),
    [comment, setComment] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = () =>
    api<Promotion>("/promotions/" + id)
      .then(setP)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [id]);
  // Reviews, gates and test runs change while it is open.
  useLive(
    [
      `api:/promotions/${id}`,
      ...(p?.tests ?? []).flatMap((t) =>
        (t.runs ?? []).map((r) => `job:${r.jobId}`),
      ),
    ],
    load,
  );
  async function act(path: string, body: unknown = {}) {
    setBusy(true);
    try {
      setP(await api<Promotion>(`/promotions/${id}/${path}`, "POST", body));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!p)
    return (
      <Modal title="Promotion" onClose={onClose} wide>
        <ErrorBox error={error} />
        <LoadingPlaceholder label="Loading…" />
      </Modal>
    );
  return (
    <Modal title={`${p.sourceName} → ${p.targetName}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p className="muted">
        Requested by {p.createdBy} on {formatDateTime(p.createdAt)}
        {p.message ? " · " + p.message : ""} ·{" "}
        <Status tone={statusTone[p.status] as Tone}>{p.status}</Status>
      </p>
      <Stages p={p} />
      {p.status === "open" && p.gates.length > 0 && (
        <div className="notice" role="status">
          <strong>Before it can apply:</strong>
          <ul>
            {p.gates.map((g) => (
              <li key={g}>{g}</li>
            ))}
          </ul>
        </div>
      )}
      <Changes
        changes={p.status === "open" ? p.changes : p.result}
        tests={p.tests}
      />
      {p.reviews.length > 0 && (
        <section aria-label="Reviews">
          <h3>Reviews</h3>
          {p.reviews.map((r) => (
            <p key={r.reviewer}>
              <Status tone={r.approve ? "good" : "bad"}>
                {r.approve ? "approved" : "rejected"}
              </Status>{" "}
              {r.reviewer}
              {r.comment ? ": " + r.comment : ""}{" "}
              <small>{formatDateTime(r.at)}</small>
            </p>
          ))}
        </section>
      )}
      {p.status === "open" && (
        <>
          {p.createdBy !== me && (
            <div className="inline-form">
              <input
                aria-label="Review comment"
                placeholder="Comment"
                value={comment}
                onChange={(e) => setComment(e.target.value)}
              />
              <button
                disabled={busy}
                onClick={() => act("review", { approve: true, comment })}
              >
                Approve
              </button>
              <button
                disabled={busy}
                onClick={() => act("review", { approve: false, comment })}
              >
                Reject
              </button>
            </div>
          )}
          <div className="form-actions">
            <button disabled={busy} onClick={() => act("close")}>
              Close Without Applying
            </button>
            <button disabled={busy} onClick={() => act("refresh")}>
              Refresh From the Source
            </button>
            <button
              className="primary"
              disabled={busy || p.drift.length > 0}
              onClick={() => act("apply")}
            >
              Apply to {p.targetName}
            </button>
          </div>
          <p className="muted small">
            Bypass users of the target may apply before approvals and tests; a
            changed target always needs a refresh.
          </p>
        </>
      )}
    </Modal>
  );
}

function NewPromotion({
  source,
  workspaces,
  onClose,
  onCreated,
}: {
  source: string;
  workspaces: Workspace[];
  onClose: () => void;
  onCreated: (p: Promotion) => void;
}) {
  const [target, setTarget] = useState(""),
    [remotes, setRemotes] = useState<Remote[]>([]),
    [remoteWorkspaces, setRemoteWorkspaces] = useState<Workspace[]>([]),
    [remoteWs, setRemoteWs] = useState(""),
    [admins, setAdmins] = useState<User[]>([]),
    [preview, setPreview] = useState<Promotion | null>(null),
    [picked, setPicked] = useState<string[] | null>(null),
    [note, setNote] = useState(""),
    [runAs, setRunAs] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<{ promotesTo: string | null }>(`/workspaces/${source}/delivery`)
      .then((r) => setTarget(r.promotesTo ?? ""))
      .catch(() => {});
    void api<Remote[]>("/remote-instances")
      .then(setRemotes)
      .catch(() => {});
    void api<User[]>("/authentication/users")
      .then((u) =>
        setAdmins(u.filter((x) => x.role === "admin" && x.status === "active")),
      )
      .catch(() => {});
  }, [source]);
  const remote = target.startsWith("remote:") ? target.slice(7) : "";
  useEffect(() => {
    if (!remote) return;
    void api<Workspace[]>(`/remote-instances/${remote}/workspaces`)
      .then(setRemoteWorkspaces)
      .catch((e) => setError(message(e)));
  }, [remote]);
  const input = (items?: Ref[]) => ({
    sourceId: source,
    targetId: remote ? "" : target,
    remoteId: remote,
    remoteWorkspace: remote ? remoteWs : "",
    items: items ?? [],
    message: note,
    runAs,
  });
  useEffect(() => {
    if (!target || (remote && !remoteWs)) return;
    setPreview(null);
    void api<Promotion>("/promotions/preview", "POST", input())
      .then((p) => {
        setPreview(p);
        setPicked(p.items.map((i) => i.kind + "/" + i.name));
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [target, remoteWs]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const items = (picked ?? []).map((k) => {
        const [kind, ...rest] = k.split("/");
        return { kind, name: rest.join("/") };
      });
      onCreated(await api<Promotion>("/promotions", "POST", input(items)));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Promote Changes" onClose={onClose} wide>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="From">
            <input
              readOnly
              value={workspaces.find((w) => w.id === source)?.name ?? source}
            />
          </Field>
          <Field
            helpDoc="delivery"
            label="To"
            hint="A workspace paired as this one's production is chosen for you."
          >
            <select
              required
              value={target}
              onChange={(e) => setTarget(e.target.value)}
            >
              <option value="">Choose the target</option>
              <optgroup label="This instance">
                {workspaces
                  .filter((w) => w.id !== source)
                  .map((w) => (
                    <option key={w.id} value={w.id}>
                      {w.name}
                    </option>
                  ))}
              </optgroup>
              {remotes.length > 0 && (
                <optgroup label="Other instances">
                  {remotes.map((r) => (
                    <option key={r.id} value={"remote:" + r.id}>
                      {r.name}
                    </option>
                  ))}
                </optgroup>
              )}
            </select>
          </Field>
          {remote && (
            <Field label="Workspace there">
              <select
                required
                value={remoteWs}
                onChange={(e) => setRemoteWs(e.target.value)}
              >
                <option value="">Choose</option>
                {remoteWorkspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {!remote && (
            <Field
              label="Run as"
              keepHint
              hint="Promoted routes, Schedules and triggers run as this administrator in the target."
            >
              <select value={runAs} onChange={(e) => setRunAs(e.target.value)}>
                <option value="">Whoever applies it</option>
                {admins.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.username}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Message">
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder="What this release does"
            />
          </Field>
        </div>
        {preview && preview.items.length === 0 && (
          <Empty title="Nothing to Promote">
            The target already has what this workspace has.
          </Empty>
        )}
        {preview && preview.items.length > 0 && (
          <>
            <h3>Items That Differ</h3>
            <HelpTip doc="delivery" className="muted small">
              What they need (the Actions a Flow runs, what a route starts)
              comes with them.
            </HelpTip>
            {preview.changes?.map((c) => {
              const key = c.kind + "/" + c.name;
              return (
                <label className="check" key={key}>
                  <input
                    type="checkbox"
                    checked={picked?.includes(key) ?? false}
                    onChange={(e) =>
                      setPicked(
                        e.target.checked
                          ? [...(picked ?? []), key]
                          : (picked ?? []).filter((k) => k !== key),
                      )
                    }
                  />
                  <Badge tone={c.op === "create" ? "good" : "warn"}>
                    {c.op}
                  </Badge>{" "}
                  {kindLabels[c.kind]} {c.name}
                </label>
              );
            })}
            <Changes
              changes={preview.changes?.filter((c) =>
                picked?.includes(c.kind + "/" + c.name),
              )}
              tests={preview.tests}
            />
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !picked?.length}>
            Request Promotion
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RemoteInstances() {
  const [list, setList] = useState<Remote[]>([]),
    [form, setForm] = useState({
      name: "",
      url: "",
      token: "",
      ca: "",
      requireApprovals: 1,
      requireCi: false,
    }),
    [error, setError] = useState("");
  const load = () =>
    api<Remote[]>("/remote-instances")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function add(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/remote-instances", "POST", form);
      setForm({
        name: "",
        url: "",
        token: "",
        ca: "",
        requireApprovals: 1,
        requireCi: false,
      });
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <details className="panel">
      <summary>Other Instances to Promote to ({list.length})</summary>
      <ErrorBox error={error} />
      {list.map((r) => (
        <div className="security-row" key={r.id}>
          <div>
            <strong>{r.name}</strong>
            <small>
              {r.url} · {r.requireApprovals} approval(s)
              {r.requireCi ? " · passing tests" : ""}
            </small>
          </div>
          <button
            className="danger"
            onClick={async () => {
              await api("/remote-instances/" + r.id, "DELETE");
              await load();
            }}
          >
            Remove
          </button>
        </div>
      ))}
      <form
        onSubmit={add}
        className="form-grid"
        aria-label="Add a remote instance"
      >
        <Field label="Name">
          <input
            required
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Address">
          <input
            required
            placeholder="https://wmi.example.org"
            value={form.url}
            onChange={(e) => setForm({ ...form, url: e.target.value })}
          />
        </Field>
        <Field
          label="API key there"
          keepHint
          hint="An administrator's key; it must bypass the target's protection."
        >
          <input
            required
            type="password"
            value={form.token}
            onChange={(e) => setForm({ ...form, token: e.target.value })}
          />
        </Field>
        <Field label="Approvals needed here">
          <input
            type="number"
            min={0}
            max={10}
            value={form.requireApprovals}
            onChange={(e) =>
              setForm({ ...form, requireApprovals: Number(e.target.value) })
            }
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.requireCi}
            onChange={(e) => setForm({ ...form, requireCi: e.target.checked })}
          />
          Require passing tests
        </label>
        <button className="primary">Add Instance</button>
      </form>
    </details>
  );
}

/** Promotions from and to this workspace, with review, tests and drift checks. */
export default function Promotions({
  workspaceId,
  workspaces,
  me,
}: {
  workspaceId: string;
  workspaces: Workspace[];
  me: string;
}) {
  const [list, setList] = useState<Promotion[]>([]),
    [open, setOpen] = useState(""),
    [creating, setCreating] = useState(false),
    [protectedHere, setProtected] = useState(false),
    [error, setError] = useState(""),
    [loaded, setLoaded] = useState(false);
  async function load() {
    try {
      setList(await api<Promotion[]>("/promotions?workspace=" + workspaceId));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoaded(true);
    }
  }
  useEffect(() => {
    void load();
    void api<{ protected: boolean }>(`/workspaces/${workspaceId}/delivery`)
      .then((r) => setProtected(r.protected))
      .catch(() => {});
  }, [workspaceId]);
  return (
    <>
      <SectionTitle
        helpDoc="delivery"
        eyebrow="DELIVERY"
        title="Changes & Promotion"
        description="Promote reviewed, tested items from development to production, here or on another instance."
        action={
          <div className="button-row">
            <button onClick={load}>
              <RefreshCw size={17} />
              Refresh
            </button>
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={17} />
              Promote Changes
            </button>
          </div>
        }
      />
      {protectedHere && (
        <p className="notice production-banner">
          <Lock size={16} /> <strong>Production</strong> · this workspace is
          protected: its items change by promotion.
        </p>
      )}
      <ErrorBox error={error} />
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>PROMOTION</th>
              <th>ITEMS</th>
              <th>STATUS</th>
              <th>REQUESTED</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {list.map((p) => (
              <tr key={p.id}>
                <td>
                  <strong>
                    {p.sourceName} <ArrowRight size={14} /> {p.targetName}
                  </strong>
                  <small>{p.message}</small>
                </td>
                <td>{p.items.map((i) => i.name).join(", ")}</td>
                <td>
                  <Status tone={statusTone[p.status] as Tone}>
                    {p.status}
                  </Status>
                </td>
                <td>
                  {p.createdBy} <small>{formatDateTime(p.createdAt)}</small>
                </td>
                <td>
                  <button onClick={() => setOpen(p.id)}>Review</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {!loaded && <LoadingPlaceholder label="Loading promotions…" inset />}
        {loaded && list.length === 0 && (
          <Empty
            title="No Promotions Yet"
            action={
              <button type="button" onClick={() => setCreating(true)}>
                Promote Changes
              </button>
            }
          >
            <HelpTip as="span" doc="delivery">
              Promote changes to send this workspace's items to another
              workspace or instance.
            </HelpTip>
          </Empty>
        )}
      </TableWrap>
      <RemoteInstances />
      {open && (
        <PromotionDialog
          id={open}
          me={me}
          onClose={() => {
            setOpen("");
            void load();
          }}
        />
      )}
      {creating && (
        <NewPromotion
          source={workspaceId}
          workspaces={workspaces}
          onClose={() => setCreating(false)}
          onCreated={(p) => {
            setCreating(false);
            setOpen(p.id);
            void load();
          }}
        />
      )}
    </>
  );
}
