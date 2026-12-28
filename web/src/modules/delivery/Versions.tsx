import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { History, RefreshCw } from "lucide-react";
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
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type Item = {
  kind: string;
  name: string;
  folder?: string;
  spec: Record<string, unknown>;
};
export type Version = {
  id: string;
  workspaceId: string | null;
  kind: string;
  itemId: string;
  name: string;
  number: number;
  message: string;
  hash: string;
  author: string;
  createdAt: string;
  item?: Item;
  value?: string;
  secret?: boolean;
};

/** Shows a line diff: removed lines red, added green, skipped stretches muted. */
export function DiffView({
  text,
  label = "Differences",
}: {
  text: string;
  label?: string;
}) {
  if (!text) return <p className="muted">No differences.</p>;
  return (
    <pre className="diff-view" aria-label={label}>
      {text
        .replace(/\n$/, "")
        .split("\n")
        .map((l, i) => (
          <span
            key={i}
            className={
              l.startsWith("+ ")
                ? "diff-add"
                : l.startsWith("- ")
                  ? "diff-remove"
                  : l.startsWith("@@")
                    ? "diff-skip"
                    : ""
            }
          >
            {l + "\n"}
          </span>
        ))}
    </pre>
  );
}

export const kindLabels: Record<string, string> = {
  action: "Action",
  flow: "Flow",
  app: "App",
  route: "HTTP route",
  schedule: "Schedule",
  trigger: "Trigger",
  variable: "Variable",
};

function VersionDialog({
  version,
  onClose,
  onDeployed,
}: {
  version: Version;
  onClose: () => void;
  onDeployed: () => void;
}) {
  const [against, setAgainst] = useState("previous"),
    [diff, setDiff] = useState<string | null>(null),
    [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    setDiff(null);
    void api<{ diff: string }>(
      `/item-versions/${version.id}/diff?against=${against}`,
    )
      .then((d) => setDiff(d.diff))
      .catch((e) => setError(message(e)));
  }, [version.id, against]);
  async function redeploy() {
    setBusy(true);
    try {
      await api(`/item-versions/${version.id}/redeploy`, "POST", {
        message: note,
      });
      onDeployed();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`${kindLabels[version.kind] ?? version.kind} ${version.name} · Version ${version.number}`}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      <p className="muted">
        Deployed by {version.author} on {formatDateTime(version.createdAt)}
        {version.message ? " · " + version.message : ""}
      </p>
      <div className="toolbar">
        <label className="inline-label">
          Compare with
          <select
            value={against}
            onChange={(e) => setAgainst(e.target.value)}
            aria-label="Compare with"
          >
            <option value="previous">the version before it</option>
            <option value="current">what is deployed now</option>
          </select>
        </label>
      </div>
      {diff === null ? <p>Comparing…</p> : <DiffView text={diff} />}
      <div className="inline-form">
        <Field
          helpDoc="delivery"
          label="Deploy message"
          hint="Redeploying makes this version current again, as a new version."
        >
          <input
            value={note}
            placeholder={`Redeploy version ${version.number}`}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <button className="primary" disabled={busy} onClick={redeploy}>
          Redeploy Version {version.number}
        </button>
      </div>
    </Modal>
  );
}

/** The deployed versions of a workspace's items and its variables. */
export default function Versions({ workspaceId }: { workspaceId: string }) {
  const [list, setList] = useState<Version[]>([]),
    [kind, setKind] = useState(""),
    [name, setName] = useState(""),
    [open, setOpen] = useState<Version | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [loaded, setLoaded] = useState(false);
  async function load() {
    try {
      const q = new URLSearchParams({ kind, name });
      if (kind !== "variable") q.set("workspace", workspaceId);
      setList(await api<Version[]>("/item-versions?" + q.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoaded(true);
    }
  }
  useEffect(() => {
    void load();
  }, [workspaceId, kind, name]);
  return (
    <>
      <SectionTitle
        helpDoc="delivery"
        eyebrow="DELIVERY"
        title="Versions"
        description="Every deployment of this workspace's items, with its message: compare versions and redeploy an earlier one."
        action={
          <button onClick={load}>
            <RefreshCw size={17} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="toolbar">
        <History size={18} />
        <select
          aria-label="Kind"
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          <option value="">All kinds</option>
          {Object.entries(kindLabels).map(([k, v]) => (
            <option key={k} value={k}>
              {v === "Variable" ? "Variables (all workspaces)" : v + "s"}
            </option>
          ))}
        </select>
        <input
          aria-label="Item name"
          placeholder="Item name"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </div>
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Item</th>
              <th>Version</th>
              <th>Message</th>
              <th>By</th>
              <th>Deployed</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {list.map((v) => (
              <tr key={v.id}>
                <td>
                  <strong>{v.name}</strong>
                  <small>{kindLabels[v.kind] ?? v.kind}</small>
                </td>
                <td>
                  <Badge>v{v.number}</Badge>
                </td>
                <td>
                  {v.message || <span className="muted">No message</span>}
                </td>
                <td>{v.author}</td>
                <td>{formatDateTime(v.createdAt)}</td>
                <td>
                  <button onClick={() => setOpen(v)}>
                    Compare or Redeploy
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {!loaded && <LoadingPlaceholder label="Loading versions…" inset />}
        {loaded && list.length === 0 && (
          <Empty title="No Versions Yet">
            <HelpTip as="span" doc="delivery">
              Deploying an item keeps a version of it here.
            </HelpTip>
          </Empty>
        )}
      </TableWrap>
      {open && (
        <VersionDialog
          version={open}
          onClose={() => setOpen(null)}
          onDeployed={() => {
            setOpen(null);
            setNotice(`Redeployed ${open.name} version ${open.number}.`);
            void load();
          }}
        />
      )}
    </>
  );
}
