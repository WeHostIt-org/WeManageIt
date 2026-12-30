// Resources (docs/CLOUD.md, "Resources"): the snapshots, volumes,
// addresses, firewalls, networks and SSH keys of the accounts, adding one
// and asking to delete one. Everything read from a provider is plain text.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDate } from "../../lib/datetime";
import {
  BreakableName,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import FilterBar from "../../components/FilterBar";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  deleteBlock,
  needsPlace,
  resourceAbout,
  resourceKinds,
  resourceName,
  resourceProblem,
  type FirewallTemplate,
  type Resource,
  type ResourceInput,
  type ResourceKind,
  type ResourceOperation,
} from "./account";
import {
  firstPage,
  opStateLabels,
  opStateTone,
  type Catalog,
  type CloudServer,
  type Connection,
} from "./model";
import { usePhone } from "./phone";

const kindList = Object.keys(resourceKinds) as ResourceKind[];

export function ResourcesTab({
  conns,
  servers,
  paused,
  stopped,
  onOpenServer,
}: {
  conns: Connection[];
  servers: CloudServer[];
  /** paused holds the view still; stopped is the kill switch. */
  paused: boolean;
  stopped: boolean;
  onOpenServer: (id: string) => void;
}) {
  const [data, setData] = useState<{
      resources: Resource[];
      restricted: boolean;
    } | null>(null),
    [ops, setOps] = useState<ResourceOperation[]>([]),
    [error, setError] = useState(""),
    [search, setSearch] = useState(""),
    [kind, setKind] = useState<"" | ResourceKind>(""),
    [connection, setConnection] = useState(""),
    [all, setAll] = useState(false),
    [adding, setAdding] = useState(false),
    [deleting, setDeleting] = useState<Resource | null>(null);
  const phone = usePhone();
  async function load() {
    try {
      const [r, o] = await Promise.all([
        api<{ resources: Resource[]; restricted: boolean }>("/cloud/resources"),
        api<ResourceOperation[]>("/cloud/resource-operations"),
      ]);
      setData(r);
      setOps(o);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useLive(["api:/cloud"], load, { enabled: !paused });
  async function cancel(o: ResourceOperation) {
    if (
      !(await confirmAction({
        title: `Cancel the Change of “${o.name}”?`,
        body: "Nothing has been sent to the provider yet.",
        confirmLabel: "Cancel Change",
      }))
    )
      return;
    try {
      await api(`/cloud/resource-operations/${o.id}/cancel`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void load();
  }
  if (!data) return <ErrorBox error={error} />;
  const q = search.trim().toLowerCase();
  const listed = data.resources.filter(
    (r) =>
      (!kind || r.kind === kind) &&
      (!connection || r.providerId === connection) &&
      (!q ||
        [r.name, r.externalId, r.detail, r.serverName, r.location].some((v) =>
          v.toLowerCase().includes(q),
        )),
  );
  const rows = firstPage(listed, phone, all);
  const changeable = conns.filter((c) => c.actions);
  const broken = conns.filter((c) => c.resourcesMessage);
  const chips = [
    kind && {
      key: "kind",
      label: `Kind: ${resourceKinds[kind].many}`,
      remove: () => setKind(""),
    },
    connection && {
      key: "connection",
      label: `Connection: ${conns.find((c) => c.id === connection)?.name ?? ""}`,
      remove: () => setConnection(""),
    },
  ].filter(Boolean) as { key: string; label: string; remove: () => void }[];
  return (
    <>
      <ErrorBox error={error} />
      {broken.map((c) => (
        <p key={c.id} className="notice" role="note">
          {c.name}: {c.resourcesMessage}
        </p>
      ))}
      <Panel
        className="cl-list"
        title="Resources"
        detail="What the accounts hold beside servers, read every half hour."
        flush
        action={
          changeable.length > 0 &&
          !stopped && (
            <button type="button" onClick={() => setAdding(true)}>
              <Plus size={16} aria-hidden="true" /> New Resource
            </button>
          )
        }
      >
        {data.resources.length === 0 ? (
          <Empty title="No Resources">
            {data.restricted
              ? "None belong to the Servers you can read."
              : "The connected accounts hold no snapshots, volumes, addresses, firewalls, networks or SSH keys, or they have not been read yet."}
          </Empty>
        ) : (
          <>
            <FilterBar
              search={search}
              onSearch={setSearch}
              searchLabel="Search Resources"
              placeholder="Name, ID, address or server…"
              chips={chips}
              shown={listed.length}
              total={data.resources.length}
              noun="resources"
              onClear={() => {
                setSearch("");
                setKind("");
                setConnection("");
              }}
            >
              <Field label="Kind">
                <select
                  value={kind}
                  onChange={(e) => setKind(e.target.value as "" | ResourceKind)}
                >
                  <option value="">All</option>
                  {kindList.map((k) => (
                    <option key={k} value={k}>
                      {resourceKinds[k].many}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Connection">
                <select
                  value={connection}
                  onChange={(e) => setConnection(e.target.value)}
                >
                  <option value="">All</option>
                  {conns.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
                </select>
              </Field>
            </FilterBar>
            <TableWrap label="Cloud resources">
              <table>
                <thead>
                  <tr>
                    <th>Resource</th>
                    <th>Used By</th>
                    <th>Estimated Monthly</th>
                    <th>State</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => {
                    const why = deleteBlock(
                      r,
                      conns.find((c) => c.id === r.providerId),
                      stopped,
                    );
                    return (
                      <tr key={r.id}>
                        <td>
                          <strong>
                            <BreakableName name={resourceName(r)} />
                          </strong>
                          <small>
                            <BreakableName name={resourceAbout(r)} />
                          </small>
                        </td>
                        <td>
                          {r.serverName ? (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => onOpenServer(r.serverId)}
                            >
                              <BreakableName name={r.serverName} />
                            </button>
                          ) : r.unusedSince ? (
                            <Status tone="warn">
                              Nothing Since {formatDate(r.unusedSince)}
                            </Status>
                          ) : r.inUse ? (
                            "In use"
                          ) : (
                            <span className="muted">—</span>
                          )}
                          {r.purpose === "schedule" && <small>Scheduled</small>}
                        </td>
                        <td>
                          {Number(r.monthly) > 0
                            ? `${r.monthly} ${r.currency}`
                            : "—"}
                        </td>
                        <td>
                          <Status
                            tone={
                              r.waiting
                                ? "warn"
                                : r.origin === "created"
                                  ? "good"
                                  : "neutral"
                            }
                          >
                            {r.waiting
                              ? "Change Waiting"
                              : r.origin === "created"
                                ? "Made by WeManageIt"
                                : "Found in the Account"}
                          </Status>
                          {r.status && r.status !== "available" && (
                            <small>
                              <BreakableName name={r.status} />
                            </small>
                          )}
                        </td>
                        <td>
                          <ActionGroup
                            target={resourceName(r)}
                            main={[]}
                            more={[
                              {
                                label: "Delete…",
                                icon: Trash2,
                                danger: true,
                                disabled: !!why,
                                reason: why,
                                showReason: true,
                                onSelect: () => setDeleting(r),
                              },
                            ]}
                          />
                        </td>
                      </tr>
                    );
                  })}
                  {!listed.length && (
                    <tr>
                      <td colSpan={5} className="muted">
                        No resources match.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </TableWrap>
            {rows.length < listed.length && (
              <p className="panel-note">
                <button type="button" onClick={() => setAll(true)}>
                  Show All {listed.length}
                </button>
              </p>
            )}
          </>
        )}
      </Panel>
      {ops.length > 0 && (
        <Panel title="Changes to Resources" flush>
          <TableWrap label="Changes to resources">
            <table>
              <thead>
                <tr>
                  <th>Change</th>
                  <th>State</th>
                  <th>Asked By</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {firstPage(ops, true, false).map((o) => (
                  <tr key={o.id}>
                    <td>
                      <strong>
                        {o.kind === "create" ? "Add" : "Delete"}{" "}
                        <BreakableName name={o.name} />
                      </strong>
                      <small>
                        {resourceKinds[o.resourceKind].one} · {o.connection}
                        {o.kind === "create" &&
                          Number(o.monthly) > 0 &&
                          ` · ${o.monthly} ${o.currency}/month`}
                      </small>
                    </td>
                    <td>
                      <Status tone={opStateTone(o.state)}>
                        {opStateLabels[o.state]}
                      </Status>
                      {o.message && (
                        <small>
                          <BreakableName name={o.message} />
                        </small>
                      )}
                    </td>
                    <td>
                      {o.requestedBy}
                      <small>
                        <Ago at={o.createdAt} />
                        {o.answeredBy && ` · answered by ${o.answeredBy}`}
                      </small>
                    </td>
                    <td>
                      {(o.state === "approval" || o.state === "queued") && (
                        <button
                          type="button"
                          aria-label={"Cancel change of " + o.name}
                          onClick={() => void cancel(o)}
                        >
                          Cancel
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      )}
      {adding && (
        <AddDialog
          conns={changeable}
          servers={servers}
          onClose={() => setAdding(false)}
          onDone={() => {
            setAdding(false);
            void load();
          }}
        />
      )}
      {deleting && (
        <DeleteResource
          resource={deleting}
          onClose={() => setDeleting(null)}
          onDone={() => {
            setDeleting(null);
            void load();
          }}
        />
      )}
    </>
  );
}

const gone: Record<ResourceKind, string> = {
  snapshot:
    "The provider deletes the snapshot; no server can be restored from it afterwards.",
  volume: "The provider deletes the volume and everything on it.",
  ip: "The provider takes the address back, and may give it to somebody else.",
  firewall: "The provider deletes the firewall and its rules.",
  network: "The provider deletes the private network.",
  "ssh-key":
    "New servers cannot be given this key any more. Servers that have it keep it.",
};

/** DeleteResource asks for a delete, which always waits for an approval. */
export function DeleteResource({
  resource: r,
  onClose,
  onDone,
}: {
  resource: Resource;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const name = resourceName(r);
  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/resources/${r.id}/delete`, "POST", { confirm });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Delete “${name}”?`} onClose={onClose}>
      <form onSubmit={send}>
        <ErrorBox error={error} />
        <p>{gone[r.kind]} This cannot be undone.</p>
        <p>
          {r.origin === "found" && "WeManageIt did not make it. "}
          The delete waits in Approvals until someone approves it.
        </p>
        <Field label={`Type ${name} to Confirm`}>
          <input
            className="mono"
            value={confirm}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="danger"
            disabled={busy || confirm.trim() !== name}
          >
            Ask to Delete
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AddDialog({
  conns,
  servers,
  onClose,
  onDone,
}: {
  conns: Connection[];
  servers: CloudServer[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [v, setV] = useState<ResourceInput>({
      connection: conns[0].id,
      kind: "volume",
      name: "",
      location: "",
      sizeGb: 50,
      serverId: "",
      publicKey: "",
      range: "10.0.0.0/16",
      templateId: "",
    }),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [templates, setTemplates] = useState<FirewallTemplate[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<ResourceInput>) => setV((x) => ({ ...x, ...p }));
  useEffect(() => {
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${v.connection}/catalog`)
      .then((c) => {
        setCatalog(c);
        set({ location: c.locations[0]?.id ?? "", serverId: "" });
      })
      .catch((e) => setError(message(e)));
  }, [v.connection]);
  useEffect(() => {
    api<FirewallTemplate[]>("/cloud/firewall-templates")
      .then((t) => {
        setTemplates(t);
        set({ templateId: t[0]?.id ?? "" });
      })
      .catch(() => setTemplates([]));
  }, []);
  const provider = conns.find((c) => c.id === v.connection)?.provider ?? "";
  const own = servers.filter(
    (s) => s.providerId === v.connection && s.kind === "managed",
  );
  const problem = resourceProblem(v, provider);
  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/cloud/resources", "POST", v);
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="New Resource" onClose={onClose}>
      <form onSubmit={send}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Kind">
            <select
              value={v.kind}
              onChange={(e) => set({ kind: e.target.value as ResourceKind })}
            >
              {kindList
                .filter((k) => resourceKinds[k].add)
                .map((k) => (
                  <option key={k} value={k}>
                    {resourceKinds[k].one}
                  </option>
                ))}
            </select>
          </Field>
          <Field label="Connection">
            <select
              value={v.connection}
              onChange={(e) => set({ connection: e.target.value })}
            >
              {conns.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Name">
            <input
              className="mono"
              value={v.name}
              maxLength={63}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => set({ name: e.target.value })}
              required
            />
          </Field>
          {v.kind === "volume" && (
            <>
              <Field label="Size (GB)">
                <input
                  type="number"
                  min={10}
                  max={10000}
                  value={v.sizeGb}
                  onChange={(e) => set({ sizeGb: Number(e.target.value) })}
                />
              </Field>
              <Field label="Attach To">
                <select
                  value={v.serverId}
                  onChange={(e) => set({ serverId: e.target.value })}
                >
                  <option value="">Nothing</option>
                  {own.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          )}
          {v.kind === "network" && (
            <Field label="Range">
              <input
                className="mono"
                value={v.range}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => set({ range: e.target.value })}
              />
            </Field>
          )}
          {v.kind === "firewall" && (
            <Field label="Firewall Template">
              <select
                value={v.templateId}
                onChange={(e) => set({ templateId: e.target.value })}
              >
                {!templates.length && <option value="">None Yet</option>}
                {templates.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {needsPlace(v, provider) && (
            <Field label="Location">
              <select
                value={v.location}
                onChange={(e) => set({ location: e.target.value })}
              >
                {(catalog?.locations ?? []).map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.name} ({l.id})
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>
        {v.kind === "ssh-key" && (
          <Field label="Public Key">
            <textarea
              className="mono"
              rows={3}
              value={v.publicKey}
              spellCheck={false}
              onChange={(e) => set({ publicKey: e.target.value })}
            />
          </Field>
        )}
        {v.kind === "volume" && (
          <p>
            A volume is billed until it is deleted. Its price counts toward the
            connection&apos;s most monthly cost.
          </p>
        )}
        {problem && v.name && (
          <p className="help-text" role="status">
            {problem}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !!problem}
          >
            Create {resourceKinds[v.kind].one}
          </button>
        </div>
      </form>
    </Modal>
  );
}
