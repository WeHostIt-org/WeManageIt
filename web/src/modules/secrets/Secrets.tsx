// Secrets (docs/SECRETS.md): every secret WeManageIt keeps or refers to,
// what uses each one, what needs attention, and revealing, creating and
// deleting them. Lists hold metadata only; a value is shown in RevealDialog
// and nowhere else.
import { useEffect, useMemo, useState } from "react";
import {
  Archive,
  Eye,
  Flame,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { knownCount, ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, SectionTitle } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { AccessPanel, AccessTab, MyAccessTab } from "./Access";
import { CreateDialog, DeleteDialog, EditDialog } from "./Dialogs";
import { ExposureTab } from "./Exposure";
import { FilesTab } from "./Files";
import { MasterKeyTab } from "./MasterKey";
import { ReportsTab } from "./Reports";
import RevealDialog from "./RevealDialog";
import { ReasonField, RotationPanel, RotationsTab } from "./Rotation";
import { AdoptDialog, MoveDialog, ValueDialog } from "./Store";
import {
  counts,
  findingLabels,
  findingTone,
  matches,
  numberFields,
  pendingText,
  reasonProblem,
  requestState,
  sensitivities,
  settingsChanges,
  settingsInput,
  settingsProblems,
  strictness,
  turnsOff,
  usageKind,
  usesText,
  type Detail,
  type Edge,
  type Filter,
  type Finding,
  type Inventory,
  type Secret,
  type SecretRequest,
  type Settings,
  type SettingsView,
  type Usage,
} from "./model";
import "./secrets.css";

type TabId =
  | "inventory"
  | "map"
  | "access"
  | "rotations"
  | "exposure"
  | "files"
  | "reports"
  | "master-key"
  | "settings"
  | "mine";
const tabs: { id: TabId; label: string }[] = [
  { id: "inventory", label: "Inventory" },
  { id: "map", label: "Usage Map" },
  { id: "access", label: "Access" },
  { id: "rotations", label: "Rotations" },
  { id: "exposure", label: "Exposure" },
  { id: "files", label: "Config Files" },
  { id: "reports", label: "Reports" },
  { id: "master-key", label: "Master Key" },
  { id: "settings", label: "Settings" },
  { id: "mine", label: "My Access" },
];

/** place reads the tab and the open secret from the address. */
export function place(hash: string): { tab: TabId; secret: string } {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  const tab = tabs.find((t) => t.id === q.get("tab"));
  return { tab: tab?.id ?? "inventory", secret: q.get("secret") ?? "" };
}

function go(tab: TabId, secret = "") {
  const q = new URLSearchParams();
  if (tab !== "inventory") q.set("tab", tab);
  if (secret) q.set("secret", secret);
  const s = q.toString();
  history.replaceState(null, "", "#Secrets" + (s ? "?" + s : ""));
}

export function Findings({ list }: { list: Finding[] }) {
  if (list.length === 0) return <Status tone="good">None</Status>;
  return (
    <ul className="secret-findings">
      {list.map((f) => (
        <li key={f.kind}>
          <Status tone={findingTone(f)}>{f.text}</Status>
        </li>
      ))}
    </ul>
  );
}

/** SecretsTable is the inventory's list: metadata, never a value. */
export function SecretsTable({
  items,
  onOpen,
  onReveal,
  onEdit,
  onDelete,
}: {
  items: Secret[];
  onOpen: (s: Secret) => void;
  onReveal: (s: Secret) => void;
  onEdit: (s: Secret) => void;
  onDelete: (s: Secret) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Secrets">
        <thead>
          <tr>
            <th>NAME</th>
            <th>KEPT IN</th>
            <th>OWNER</th>
            <th>USED BY</th>
            <th>LAST CHANGED</th>
            <th>FINDINGS</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {items.map((s) => (
            <tr key={s.id}>
              <td>
                <button
                  type="button"
                  className="text-button"
                  onClick={() => onOpen(s)}
                >
                  {s.name}
                </button>
                {s.purpose && <div className="muted">{s.purpose}</div>}
                {s.production && <Status tone="neutral">Production</Status>}
                {s.gone && <Status tone="neutral">Deleted</Status>}
              </td>
              <td>
                {s.sourceLabel}
                {s.detail && <div className="muted">{s.detail}</div>}
              </td>
              <td>{s.owner || <span className="muted">Not set</span>}</td>
              <td>{usesText(s)}</td>
              <td>
                {s.changedAt || s.createdAt ? (
                  <Ago at={(s.changedAt ?? s.createdAt)!} />
                ) : (
                  <span className="muted">Unknown</span>
                )}
              </td>
              <td>
                <Findings list={s.findings} />
              </td>
              <td>
                {!s.gone && (
                  <ActionGroup
                    target={s.name}
                    main={
                      s.canReveal
                        ? [
                            {
                              label: "Reveal",
                              icon: Eye,
                              onSelect: () => onReveal(s),
                            },
                          ]
                        : []
                    }
                    more={[
                      {
                        label: "Edit Details",
                        icon: Pencil,
                        onSelect: () => onEdit(s),
                      },
                      {
                        label: "Delete Secret",
                        icon: Trash2,
                        danger: true,
                        disabled: !s.canDelete,
                        reason: s.canDelete
                          ? undefined
                          : "Delete it where it is kept.",
                        showReason: true,
                        onSelect: () => onDelete(s),
                      },
                    ]}
                  />
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function UsageTable({ usages }: { usages: Usage[] }) {
  return (
    <div className="table-scroll">
      <table aria-label="What uses this secret">
        <thead>
          <tr>
            <th>NAME</th>
            <th>KIND</th>
            <th>SERVER</th>
            <th>A NEW VALUE</th>
          </tr>
        </thead>
        <tbody>
          {usages.map((u) => (
            <tr key={u.kind + u.ref}>
              <td>
                {u.name}
                {u.detail && <div className="muted">{u.detail}</div>}
              </td>
              <td>{usageKind(u.kind)}</td>
              <td>{u.server || <span className="muted">None</span>}</td>
              <td>
                {u.redeploy ? "Needs a redeploy" : "Is read on the next run"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function RequestsTable({
  requests,
  onOpen,
}: {
  requests: SecretRequest[];
  onOpen: (r: SecretRequest) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Reveals and deletes">
        <thead>
          <tr>
            <th>WHEN</th>
            <th>WHO</th>
            <th>WHAT</th>
            <th>REASON</th>
            <th>STATE</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {requests.map((r) => {
            const st = requestState(r);
            return (
              <tr key={r.id}>
                <td>
                  <Ago at={r.createdAt} />
                </td>
                <td>{r.username}</td>
                <td>
                  {r.breakGlass
                    ? "Break-glass reveal"
                    : {
                        reveal: "Reveal",
                        delete: "Forced delete",
                        production: "No longer production",
                        store: "Move to a backend",
                      }[r.kind]}
                </td>
                <td>{r.reason}</td>
                <td>
                  <Status tone={st.tone}>{st.text}</Status>
                  {r.approver && <div className="muted">by {r.approver}</div>}
                </td>
                <td>
                  {r.canOpen && (
                    <button type="button" onClick={() => onOpen(r)}>
                      Open Value
                    </button>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

type Dialog =
  | { kind: "create" }
  | { kind: "edit" | "delete" | "move" | "value" | "adopt"; secret: Secret }
  | { kind: "reveal"; secret: Secret; request?: undefined }
  | { kind: "glass"; secret: Secret }
  | { kind: "open"; secret: Secret; request: string };

function DetailView({
  id,
  version,
  onBack,
  onDialog,
}: {
  id: string;
  version: number;
  onBack: () => void;
  onDialog: (d: Dialog) => void;
}) {
  const read = useList<Detail>(`/secrets/${id}`);
  const { reload } = read;
  useEffect(() => {
    if (version) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [version]);
  const s = read.data?.secret;
  const when = (at: string | null) => (at ? formatDateTime(at) : "Unknown");
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Secrets", onClick: onBack },
          { label: s?.name ?? "Secret" },
        ]}
        title={s?.name ?? "Secret"}
        kind="Secret"
        meta={s && s.sourceLabel + (s.detail ? ", " + s.detail : "")}
        actions={
          s &&
          !s.gone && (
            <ActionGroup
              variant="header"
              target={s.name}
              main={[
                ...(s.canReveal
                  ? [
                      {
                        label: "Reveal",
                        icon: Eye,
                        onSelect: () => onDialog({ kind: "reveal", secret: s }),
                      },
                    ]
                  : []),
                {
                  label: "Edit Details",
                  icon: Pencil,
                  onSelect: () => onDialog({ kind: "edit", secret: s }),
                },
              ]}
              more={[
                ...(s.source === "shared" && s.reference
                  ? [
                      s.managed
                        ? {
                            label: "Set a New Value",
                            icon: KeyRound,
                            onSelect: () =>
                              onDialog({ kind: "value", secret: s }),
                          }
                        : {
                            label: "Let Core Change It",
                            icon: KeyRound,
                            onSelect: () =>
                              onDialog({ kind: "adopt", secret: s }),
                          },
                    ]
                  : []),
                ...(s.source === "shared"
                  ? [
                      {
                        label: s.reference ? "Move to Core" : "Move to Backend",
                        icon: Archive,
                        onSelect: () => onDialog({ kind: "move", secret: s }),
                      },
                    ]
                  : []),
                ...(read.data?.breakGlass && s.canReveal
                  ? [
                      {
                        label: "Break Glass",
                        icon: Flame,
                        danger: true,
                        onSelect: () => onDialog({ kind: "glass", secret: s }),
                      },
                    ]
                  : []),
                ...(s.canDelete
                  ? [
                      {
                        label: "Delete Secret",
                        icon: Trash2,
                        danger: true,
                        onSelect: () => onDialog({ kind: "delete", secret: s }),
                      },
                    ]
                  : []),
              ]}
            />
          )
        }
      />
      <ListState
        read={read}
        loading={<LoadingPlaceholder label="Loading the secret…" kind="card" />}
        empty={null}
      >
        {s && read.data && (
          <>
            <Panel title="Details">
              <Facts
                items={[
                  ["Findings", <Findings key="f" list={s.findings} />],
                  ...(s.source === "shared"
                    ? ([
                        ["Value Kept In", s.reference ? "Backend" : "Core"],
                      ] as [string, string][])
                    : []),
                  ["Owner", s.owner || "Not set"],
                  ["Purpose", s.purpose || "Not set"],
                  ["Used in Production", s.production ? "Yes" : "No"],
                  [
                    "Sensitivity",
                    sensitivities.find((x) => x.value === s.sensitivity)
                      ?.label ?? s.sensitivity,
                  ],
                  ["Expires", s.expiresAt ? when(s.expiresAt) : "Not set"],
                  ["Created", when(s.createdAt)],
                  ["Last Changed", when(s.changedAt)],
                  ["Last Used", when(s.lastUsedAt)],
                  ["Last Scanned", when(s.seenAt)],
                ]}
              />
            </Panel>
            <Panel title="Used By" flush={read.data.usages.length > 0}>
              {read.data.usages.length ? (
                <UsageTable usages={read.data.usages} />
              ) : (
                <p>
                  {s.tracked
                    ? "The last scan found nothing that uses this secret."
                    : "The usage map does not follow this kind of secret."}
                </p>
              )}
            </Panel>
            {!s.gone && (s.source === "shared" || s.source === "reference") && (
              <AccessPanel secret={s} />
            )}
            {!s.gone && (
              <RotationPanel secret={s} onChanged={() => void reload()} />
            )}
            {read.data.requests.length > 0 && (
              <Panel title="Reveals and Requests" flush>
                <RequestsTable
                  requests={read.data.requests}
                  onOpen={(r) =>
                    onDialog({ kind: "open", secret: s, request: r.id })
                  }
                />
              </Panel>
            )}
          </>
        )}
      </ListState>
    </>
  );
}

function InventoryTab({
  read,
  gone,
  onGone,
  onOpen,
  onDialog,
}: {
  read: ReturnType<typeof useList<Inventory>>;
  gone: boolean;
  onGone: (gone: boolean) => void;
  onOpen: (s: Secret) => void;
  onDialog: (d: Dialog) => void;
}) {
  const [filter, setFilter] = useState<Filter>({
    text: "",
    source: "",
    finding: "",
  });
  const items = useMemo(
    () => (read.data?.items ?? []).filter((s) => matches(s, filter)),
    [read.data, filter],
  );
  const n = read.data && counts(read.data.items);
  return (
    <>
      <MetricStrip
        label="Secrets"
        items={[
          { label: "Secrets", value: knownCount(read, n?.secrets) },
          { label: "Need Attention", value: knownCount(read, n?.attention) },
          {
            label: "Expired or Expiring",
            value: knownCount(read, n?.expiring),
          },
          { label: "Unused", value: knownCount(read, n?.unused) },
        ]}
      />
      <div className="toolbar" role="group" aria-label="Filter secrets">
        <Field label="Search">
          <input
            type="search"
            value={filter.text}
            onChange={(e) => setFilter({ ...filter, text: e.target.value })}
          />
        </Field>
        <Field label="Kept In">
          <select
            value={filter.source}
            onChange={(e) => setFilter({ ...filter, source: e.target.value })}
          >
            <option value="">Everywhere</option>
            {Object.entries(read.data?.sources ?? {})
              .sort((a, b) => a[1].localeCompare(b[1]))
              .map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
          </select>
        </Field>
        <Field label="Finding">
          <select
            value={filter.finding}
            onChange={(e) =>
              setFilter({
                ...filter,
                finding: e.target.value as Filter["finding"],
              })
            }
          >
            <option value="">All Secrets</option>
            <option value="any">Any Finding</option>
            {Object.entries(findingLabels).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={gone}
            onChange={(e) => onGone(e.target.checked)}
          />{" "}
          Show Deleted
        </label>
      </div>
      <ListState
        read={read}
        loading="Loading secrets…"
        empty={
          <Empty title="No Secrets Yet">
            Nothing in WeManageIt keeps a secret, or the first scan has not run.
          </Empty>
        }
      >
        {items.length ? (
          <Panel title="Secrets" flush>
            <SecretsTable
              items={items}
              onOpen={onOpen}
              onReveal={(secret) => onDialog({ kind: "reveal", secret })}
              onEdit={(secret) => onDialog({ kind: "edit", secret })}
              onDelete={(secret) => onDialog({ kind: "delete", secret })}
            />
          </Panel>
        ) : (
          <Empty
            title="No Secret Matches"
            action={
              <button
                type="button"
                onClick={() => setFilter({ text: "", source: "", finding: "" })}
              >
                Clear Filters
              </button>
            }
          >
            Change the search or the filters.
          </Empty>
        )}
      </ListState>
      {read.data?.scannedAt && (
        <p className="help-text">
          Last scan <Ago at={read.data.scannedAt} />.
        </p>
      )}
    </>
  );
}

export function MapTable({
  edges,
  onOpen,
}: {
  edges: Edge[];
  onOpen: (id: string) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Usage map">
        <thead>
          <tr>
            <th>SECRET</th>
            <th>USED BY</th>
            <th>KIND</th>
            <th>SERVER</th>
            <th>A NEW VALUE</th>
          </tr>
        </thead>
        <tbody>
          {edges.map((e) => (
            <tr key={e.secretId + e.usage.kind + e.usage.ref}>
              <td>
                <button
                  type="button"
                  className="text-button"
                  onClick={() => onOpen(e.secretId)}
                >
                  {e.secretName}
                </button>
              </td>
              <td>{e.usage.name}</td>
              <td>{usageKind(e.usage.kind)}</td>
              <td>{e.usage.server || <span className="muted">None</span>}</td>
              <td>
                {e.usage.redeploy
                  ? "Needs a redeploy"
                  : "Is read on the next run"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function MapTab({
  environments,
  onOpen,
}: {
  environments: Environment[];
  onOpen: (id: string) => void;
}) {
  const [server, setServer] = useState("");
  const read = useList<Edge[]>(
    "/secrets/usages" + (server ? "?server=" + encodeURIComponent(server) : ""),
    { keep: "secrets-usages" },
  );
  return (
    <>
      <div className="toolbar" role="group" aria-label="Filter the usage map">
        <Field label="Server">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            <option value="">Every Server</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ListState
        read={read}
        loading="Loading the usage map…"
        empty={
          <Empty title="No Uses Found">
            The last scan found nothing here that uses a secret.
          </Empty>
        }
      >
        <Panel title="Usage Map" flush>
          <MapTable edges={read.data ?? []} onOpen={onOpen} />
        </Panel>
      </ListState>
    </>
  );
}

function SettingsTab() {
  const [before, setBefore] = useState<SettingsView | null>(null),
    [s, setS] = useState<Settings | null>(null),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const load = () =>
    api<SettingsView>("/secrets/settings")
      .then((got) => {
        setBefore(got);
        setS(got);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), []);
  if (!s || !before)
    return error ? (
      <>
        <ErrorBox error={error} />
        <button type="button" onClick={() => void load()}>
          Retry
        </button>
      </>
    ) : (
      <LoadingPlaceholder label="Loading settings…" kind="card" />
    );
  const problems = settingsProblems(s),
    changes = settingsChanges(before, s),
    off = turnsOff(before, s),
    input = settingsInput(s, off ? reason : "");
  async function save() {
    if (
      !(await confirmAction({
        title: "Save Secrets Settings?",
        body:
          changes.join(". ") +
          "." +
          (off
            ? " Another active administrator has to approve that part first."
            : ""),
        confirmLabel: "Save Settings",
      }))
    )
      return;
    setNotice("");
    try {
      const got = await api<SettingsView>("/secrets/settings", "PUT", input);
      setBefore(got);
      setS(got);
      setReason("");
      setError("");
      setNotice(
        off && got.pending
          ? "Another administrator was asked to approve it under Approvals. Your other changes are saved."
          : "Settings saved.",
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const numbers = (group: (typeof numberFields)[number]["group"]) =>
    numberFields
      .filter((f) => f.group === group)
      .map((f) => (
        <Field key={f.key} label={f.label}>
          <input
            type="number"
            min={f.min}
            max={f.max}
            value={s[f.key]}
            onChange={(e) => setS({ ...s, [f.key]: Number(e.target.value) })}
          />
        </Field>
      ));
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {before.pending && (
        <p className="notice warning" role="status">
          {before.pending.username} asked that one administrator alone may{" "}
          {pendingText(before.pending)}. Another administrator has to approve it
          under Approvals. Reason: {before.pending.reason}
        </p>
      )}
      <Panel title="Inventory">
        <div className="form-grid">{numbers("inventory")}</div>
        <label className="check">
          <input
            type="checkbox"
            checked={s.alerts}
            onChange={(e) => setS({ ...s, alerts: e.target.checked })}
          />{" "}
          Alert About Expiring, Unused, Not Rotated and Committed Secrets
        </label>
      </Panel>
      <Panel title="Commits">
        <label className="check">
          <input
            type="checkbox"
            checked={s.commitScan}
            onChange={(e) => setS({ ...s, commitScan: e.target.checked })}
          />
          <span className="secret-option">
            Scan New Commits for Secrets
            <small className="help-text">
              Core reads what each new commit of its Git repositories adds, also
              right after a push that a webhook announces. Exposure lists what
              it finds, without the value.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.commitEntropy}
            onChange={(e) => setS({ ...s, commitEntropy: e.target.checked })}
          />
          <span className="secret-option">
            Report Random-Looking Strings
            <small className="help-text">
              Finds keys of no known kind. Turn it off if it reports too much.
            </small>
          </span>
        </label>
        <div className="form-grid">
          {numbers("commits")}
          <Field
            label="Paths to Leave Out"
            hint="One per line, such as testdata/ or *.lock. Two stars stand for any folders."
          >
            <textarea
              rows={3}
              maxLength={20000}
              spellCheck={false}
              value={s.commitExclude}
              onChange={(e) => setS({ ...s, commitExclude: e.target.value })}
            />
          </Field>
        </div>
      </Panel>
      <Panel title="Revealing">
        <Field label="Require a Second Administrator">
          <select
            value={strictness(s)}
            onChange={(e) =>
              setS({
                ...s,
                secondApprover: e.target.value === "2",
                productionApprover: e.target.value === "1",
              })
            }
          >
            <option value={0}>Never</option>
            <option value={1}>For Production Secrets</option>
            <option value={2}>For Every Secret</option>
          </select>
        </Field>
        <p className="help-text">
          The reveal or the rotation then waits until another administrator
          approves it under Approvals. With only one administrator, nobody can
          reveal such a secret.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={s.breakGlass}
            onChange={(e) => setS({ ...s, breakGlass: e.target.checked })}
          />
          <span className="secret-option">
            Allow Break-Glass
            <small className="help-text">
              In an emergency one administrator may reveal at once. Every
              administrator and the owner are told, and a critical alert opens.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.notifyOwner}
            onChange={(e) => setS({ ...s, notifyOwner: e.target.checked })}
          />{" "}
          Tell the Owner About Each Reveal
        </label>
        <div className="form-grid">{numbers("reveal")}</div>
      </Panel>
      <Panel title="Access">
        <label className="check">
          <input
            type="checkbox"
            checked={s.grantedReveals}
            onChange={(e) => setS({ ...s, grantedReveals: e.target.checked })}
          />
          <span className="secret-option">
            People With the Reveal Right May Ask for a Value
            <small className="help-text">
              An administrator approves each time. Where a second administrator
              is required, the one who gave the right does not count. While this
              is off, only administrators see values.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.bindNeedsGrant}
            onChange={(e) => setS({ ...s, bindNeedsGrant: e.target.checked })}
          />
          <span className="secret-option">
            Operators Need a Grant to Bind a Secret
            <small className="help-text">
              While this is off, whoever may save a Stack or a container can
              name any secret in it.
            </small>
          </span>
        </label>
        <div className="form-grid">
          {numbers("access")}
          <Field
            label="Host Groups Are Tags That Begin With"
            hint="Empty: every server tag is a host group."
          >
            <input
              maxLength={40}
              autoComplete="off"
              spellCheck={false}
              value={s.hostGroupTags}
              onChange={(e) => setS({ ...s, hostGroupTags: e.target.value })}
            />
          </Field>
        </div>
      </Panel>
      <Panel title="Rotation">
        <label className="check">
          <input
            type="checkbox"
            checked={s.approveRotations}
            onChange={(e) => setS({ ...s, approveRotations: e.target.checked })}
          />
          <span className="secret-option">
            Rotations Someone Starts Need a Second Administrator
            <small className="help-text">
              Scheduled rotations wait for approval by their own policy.
            </small>
          </span>
        </label>
        <div className="form-grid">{numbers("rotation")}</div>
        <p className="help-text">
          Core then destroys the old and the new value it kept to finish or undo
          the rotation. The value in use stays.
        </p>
      </Panel>
      <Panel title="Secret Backends">
        <label className="check">
          <input
            type="checkbox"
            checked={s.backendApprover}
            onChange={(e) => setS({ ...s, backendApprover: e.target.checked })}
          />
          <span className="secret-option">
            New Values in a Backend Need a Second Administrator
            <small className="help-text">
              Core does not keep the value while it waits. Give it again once
              the request is approved.
            </small>
          </span>
        </label>
        <div className="form-grid">{numbers("backends")}</div>
      </Panel>
      <Panel title="Config Files">
        <label className="check">
          <input
            type="checkbox"
            checked={s.filesApprover}
            onChange={(e) => setS({ ...s, filesApprover: e.target.checked })}
          />{" "}
          Production Releases Need a Second Administrator
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.filesDropSensitive || s.filesDropOnStop}
            disabled={s.filesDropOnStop}
            onChange={(e) =>
              setS({ ...s, filesDropSensitive: e.target.checked })
            }
          />
          <span className="secret-option">
            Remove Sensitive Files When the Agent Stops
            <small className="help-text">
              Files that are marked sensitive or hold a secret. Also when the
              agent is restarted or upgraded: they are back once it has reached
              Core. A container that starts in between does not find them.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.filesDropOnStop}
            onChange={(e) => setS({ ...s, filesDropOnStop: e.target.checked })}
          />
          <span className="secret-option">
            Remove All Files When the Agent Stops
            <small className="help-text">
              The other files too. Without this, a stopped agent leaves them
              until the Server restarts.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.aiFiles}
            onChange={(e) => setS({ ...s, aiFiles: e.target.checked })}
          />
          <span className="secret-option">
            Let AI Clients Read Config Files
            <small className="help-text">
              The text of files that are not sensitive, and the trees' values.
              Without this they see names only. They never see a secret.
            </small>
          </span>
        </label>
        <div className="form-grid">{numbers("files")}</div>
      </Panel>
      {problems.length > 0 && (
        <ul className="notice warning plain-list" role="status">
          {problems.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
      {off && (
        <Panel title="Loosen the Rules">
          <p>
            Another administrator has to approve this. If there is no other
            active administrator, it is done at once and every administrator is
            told.
          </p>
          <ReasonField value={reason} onChange={setReason} />
        </Panel>
      )}
      <div className="form-actions">
        <button
          type="submit"
          className="primary"
          disabled={
            problems.length > 0 ||
            changes.length === 0 ||
            (off && !!reasonProblem(reason))
          }
        >
          Review and Save
        </button>
      </div>
    </form>
  );
}

/** OwnAccessPage is the whole page for somebody who is no administrator. */
function OwnAccessPage({ environments }: { environments: Environment[] }) {
  const [version, setVersion] = useState(0),
    [reveal, setReveal] = useState<{
      id: string;
      name: string;
      request?: string;
    } | null>(null);
  return (
    <>
      <SectionTitle
        helpDoc="secrets"
        eyebrow="SECURITY"
        title="Secrets"
        description="The secrets you may use, and how to ask for one."
      />
      <MyAccessTab
        environments={environments}
        version={version}
        onReveal={(id, name, request) => setReveal({ id, name, request })}
      />
      {reveal && (
        <RevealDialog
          {...reveal}
          mine
          secondApprover
          onClose={() => {
            setReveal(null);
            setVersion((v) => v + 1);
          }}
        />
      )}
    </>
  );
}

export default function SecretsPage({
  environments,
  admin,
}: {
  environments: Environment[];
  admin: boolean;
}) {
  return admin ? (
    <AdminPage environments={environments} />
  ) : (
    <OwnAccessPage environments={environments} />
  );
}

const askedAgain =
  "Another administrator has to approve this under Approvals. Core keeps no value until then: do the same again once it is approved.";

function AdminPage({ environments }: { environments: Environment[] }) {
  const [at, setAt] = useState(() => place(location.hash)),
    [gone, setGone] = useState(false),
    [dialog, setDialog] = useState<Dialog | null>(null),
    [version, setVersion] = useState(0),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const read = useList<Inventory>("/secrets" + (gone ? "?gone=true" : ""), {
    keep: "secrets",
  });
  useEffect(() => {
    const follow = () => {
      if (/^#Secrets(\?|$)/.test(location.hash)) setAt(place(location.hash));
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  const show = (tab: TabId, secret = "") => {
    go(tab, secret);
    setAt({ tab, secret });
  };
  const changed = () => {
    setVersion((v) => v + 1);
    void read.reload();
  };
  const done = (text = "") => {
    setDialog(null);
    setNotice(text);
    changed();
  };
  async function scan() {
    setNotice("");
    try {
      await api("/secrets/scan", "POST");
      setError("");
      setNotice("Scan finished.");
    } catch (e) {
      setError(message(e));
    }
    changed();
  }
  return (
    <>
      {at.secret ? (
        <DetailView
          key={at.secret}
          id={at.secret}
          version={version}
          onBack={() => show(at.tab)}
          onDialog={setDialog}
        />
      ) : (
        <SectionTitle
          helpDoc="secrets"
          eyebrow="SECURITY"
          title="Secrets"
          description="Every password, key and token WeManageIt keeps or refers to, and what uses it. Values are never listed."
          action={
            <>
              <Button type="button" busyLabel="Scanning…" onClick={scan}>
                <RefreshCw size={16} aria-hidden="true" /> Scan Now
              </Button>
              <button
                type="button"
                className="primary"
                onClick={() => setDialog({ kind: "create" })}
              >
                <Plus size={16} aria-hidden="true" /> Create Secret
              </button>
            </>
          }
        />
      )}
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!at.secret && (
        <Tabs
          label="Secrets"
          tabs={tabs}
          active={at.tab}
          onChange={(t) => show(t as TabId)}
        >
          {at.tab === "inventory" && (
            <InventoryTab
              read={read}
              gone={gone}
              onGone={setGone}
              onOpen={(s) => show("inventory", s.id)}
              onDialog={setDialog}
            />
          )}
          {at.tab === "map" && (
            <MapTab
              environments={environments}
              onOpen={(id) => show("map", id)}
            />
          )}
          {at.tab === "access" && <AccessTab />}
          {at.tab === "mine" && (
            <MyAccessTab
              environments={environments}
              version={version}
              onReveal={(id) => show("mine", id)}
            />
          )}
          {at.tab === "rotations" && (
            <RotationsTab environments={environments} />
          )}
          {at.tab === "exposure" && (
            <ExposureTab
              environments={environments}
              onOpen={(id) => show("exposure", id)}
            />
          )}
          {at.tab === "files" && <FilesTab />}
          {at.tab === "reports" && <ReportsTab />}
          {at.tab === "master-key" && <MasterKeyTab />}
          {at.tab === "settings" && <SettingsTab />}
        </Tabs>
      )}
      {dialog?.kind === "create" && (
        <CreateDialog
          onClose={() => setDialog(null)}
          onSaved={(name, waiting) =>
            done(waiting ? askedAgain : `Secret “${name}” created.`)
          }
        />
      )}
      {dialog?.kind === "edit" && (
        <EditFor
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onSaved={(waiting) =>
            done(
              waiting
                ? "Details saved. Another administrator has to approve taking the production mark off."
                : "Details saved.",
            )
          }
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteDialog
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onDone={(state) =>
            done(
              state === "deleted"
                ? `Secret “${dialog.secret.name}” deleted.`
                : "Another administrator has to approve the delete under Approvals.",
            )
          }
        />
      )}
      {dialog?.kind === "move" && (
        <MoveFor
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onDone={(state) =>
            done(
              state === "moved"
                ? `Secret “${dialog.secret.name}” moved.`
                : "Another administrator has to approve the move under Approvals.",
            )
          }
        />
      )}
      {dialog?.kind === "value" && (
        <ValueDialog
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onDone={(waiting) => done(waiting ? askedAgain : "New value saved.")}
        />
      )}
      {dialog?.kind === "adopt" && (
        <AdoptDialog
          secret={dialog.secret}
          onClose={() => setDialog(null)}
          onDone={(waiting) =>
            done(
              waiting
                ? "Another administrator has to approve this under Approvals. Do the same again once it is approved."
                : `Core can now change “${dialog.secret.name}” in the backend.`,
            )
          }
        />
      )}
      {dialog?.kind === "glass" && (
        <RevealDialog
          id={dialog.secret.id}
          name={dialog.secret.name}
          secondApprover={false}
          breakGlass
          onClose={() => done()}
        />
      )}
      {(dialog?.kind === "reveal" || dialog?.kind === "open") && (
        <RevealFor dialog={dialog} onClose={() => done()} />
      )}
    </>
  );
}

/** EditFor reads whether production secrets need a second administrator. */
function EditFor(
  props: Omit<Parameters<typeof EditDialog>[0], "secondApprover">,
) {
  const read = useList<Settings>("/secrets/settings");
  return (
    <EditDialog
      {...props}
      secondApprover={!!read.data && strictness(read.data) > 0}
    />
  );
}

/** MoveFor reads whether moving the value out needs a second one. */
function MoveFor(
  props: Omit<Parameters<typeof MoveDialog>[0], "secondApprover">,
) {
  const read = useList<Settings>("/secrets/settings");
  return (
    <MoveDialog
      {...props}
      secondApprover={
        !!read.data && strictness(read.data) > (props.secret.production ? 0 : 1)
      }
    />
  );
}

/** RevealFor reads whether a second administrator is needed, so the dialog
 * says what will happen before anything is asked. */
function RevealFor({
  dialog,
  onClose,
}: {
  dialog: { kind: "reveal" | "open"; secret: Secret; request?: string };
  onClose: () => void;
}) {
  const read = useList<Settings>("/secrets/settings");
  return (
    <RevealDialog
      id={dialog.secret.id}
      name={dialog.secret.name}
      secondApprover={
        !!read.data &&
        strictness(read.data) > (dialog.secret.production ? 0 : 1)
      }
      request={dialog.request}
      onClose={onClose}
    />
  );
}
