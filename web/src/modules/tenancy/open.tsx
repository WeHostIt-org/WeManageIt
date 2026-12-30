// The modules opened inside tenants (phase TN3, docs/TENANTS.md): a
// member's notifications and API keys, and the Sections tab where Tenant
// Owners and Admins choose what each role sees. Platform staff withhold
// sections from a tenant with PlatformSectionsPanel on the Tenants page.
import { CopyValue } from "./brand";
import { pageAt } from "./nav";
import { PanelTitle } from "./title";
import { useEffect, useState, type FormEvent } from "react";
import {
  Archive,
  ArchiveRestore,
  Check,
  Copy,
  KeyRound,
  Mail,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import {
  emptyText,
  itemLevel,
  itemTitle,
  itemWhen,
  type InboxItem,
  type InboxTab,
} from "../notify/myModel";
import {
  roleLabel,
  type PlatformSections,
  type TenantSection,
  type TenantSections,
} from "./types";

type Inbox = { unread: number; items: InboxItem[] };

const inboxTabs: { id: InboxTab; label: string }[] = [
  { id: "all", label: "All" },
  { id: "unread", label: "Unread" },
  { id: "archived", label: "Archived" },
];

/** NotificationsPanel is a member's inbox in this tenant. */
export function NotificationsPanel({ readOnly }: { readOnly: boolean }) {
  const [tab, setTab] = useState<InboxTab>("all"),
    [inbox, setInbox] = useState<Inbox | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<Inbox>(`/notifications?tab=${tab}&limit=50`)
      .then((i) => {
        setInbox(i);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [tab]);
  async function act(path: string) {
    try {
      await api(path, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="inbox-title">
      <div className="tenancy-panel-head">
        <PanelTitle id="inbox-title">Notifications</PanelTitle>
        {!readOnly && (
          <button
            type="button"
            disabled={!inbox || inbox.unread === 0}
            onClick={() => void act("/notifications/read")}
          >
            <Check size={16} aria-hidden="true" /> Mark All Read
          </button>
        )}
      </div>
      <p className="help-text">
        What this tenant sends you. Notifications of other tenants you belong to
        show only there.
      </p>
      <div className="segmented" role="group" aria-label="Show">
        {inboxTabs.map((t) => (
          <button
            key={t.id}
            type="button"
            aria-pressed={tab === t.id}
            onClick={() => setTab(t.id)}
          >
            {t.label}
            {t.id === "unread" && inbox && inbox.unread > 0
              ? ` (${inbox.unread.toLocaleString()})`
              : ""}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      {!inbox ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : inbox.items.length === 0 ? (
        <Empty title="No Notifications">{emptyText[tab]}</Empty>
      ) : (
        <ul className="tenancy-inbox" aria-label="Notification list">
          {inbox.items.map((i) => (
            <li key={i.id} className={i.readAt ? "" : "unread"}>
              <div>
                <strong>{itemTitle(i)}</strong>
                <div className="muted small">
                  {/* Read state and level in words, never colour alone. */}
                  {i.readAt ? "Read" : "Unread"}
                  {itemLevel(i) && " · " + itemLevel(i)}
                  {" · "}
                  {itemWhen(i.createdAt)}
                </div>
                {i.message && i.message !== i.title && <p>{i.message}</p>}
                {pageAt(i.link ?? "") && <a href={i.link}>Open</a>}
              </div>
              {!readOnly && (
                <span className="tenancy-row-actions">
                  {tab === "archived" ? (
                    <button
                      type="button"
                      onClick={() =>
                        void act(`/notifications/${i.id}/unarchive`)
                      }
                    >
                      <ArchiveRestore size={15} aria-hidden="true" /> Unarchive
                    </button>
                  ) : (
                    <>
                      <button
                        type="button"
                        onClick={() =>
                          void act(
                            `/notifications/${i.id}/${i.readAt ? "unread" : "read"}`,
                          )
                        }
                      >
                        {i.readAt ? (
                          <Mail size={15} aria-hidden="true" />
                        ) : (
                          <Check size={15} aria-hidden="true" />
                        )}{" "}
                        {i.readAt ? "Mark Unread" : "Mark Read"}
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          void act(`/notifications/${i.id}/archive`)
                        }
                      >
                        <Archive size={15} aria-hidden="true" /> Archive
                      </button>
                    </>
                  )}
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

type APIKey = {
  id: string;
  name: string;
  role: string;
  expiresAt: string;
  lastUsed: string;
};

const keyRoles = ["viewer", "operator"] as const;
const keyRoleLabels: Record<string, string> = {
  viewer: "Read Only",
  operator: "Read and Change",
};

/** APIKeysPanel is a member's API keys for this tenant: each key acts in
 * this tenant only, and never above its maker's role here. */
export function APIKeysPanel({
  readOnly,
  canChange,
}: {
  readOnly: boolean;
  /** canChange is whether the person's role here may make changing keys. */
  canChange: boolean;
}) {
  const [keys, setKeys] = useState<APIKey[] | null>(null),
    [error, setError] = useState(""),
    [created, setCreated] = useState(""),
    [busy, setBusy] = useState(false);
  const load = () =>
    api<APIKey[]>("/me/api-keys")
      .then((k) => {
        setKeys(k);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const out = await api<{ key: string }>("/me/api-keys", "POST", {
        name: String(f.get("name") ?? ""),
        role: String(f.get("role") ?? "viewer"),
        days: Number(f.get("days")),
      });
      setCreated(out.key);
      e.currentTarget?.reset();
      await load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function revoke(k: APIKey) {
    const ok = await confirmAction({
      title: `Revoke “${k.name}”?`,
      body: "Anything using this key stops working at once.",
      confirmLabel: "Revoke Key",
      danger: true,
    });
    if (!ok) return;
    try {
      await api("/me/api-keys/" + k.id, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <section className="panel tenancy-panel" aria-labelledby="keys-title">
        <PanelTitle id="keys-title">API Keys</PanelTitle>
        <p className="help-text">
          A key acts as you, in this tenant only, and never with more than your
          role here allows. Keys you made in other tenants show only there.
        </p>
        <ErrorBox error={error} />
        {created && (
          <div className="success" role="status">
            <p>
              Copy the key now. It is not shown again.{" "}
              <span className="mono">{created}</span>
            </p>
            <button
              type="button"
              onClick={() => void navigator.clipboard?.writeText(created)}
            >
              <Copy size={15} aria-hidden="true" /> Copy Key
            </button>
          </div>
        )}
        {!keys ? (
          !error && <p aria-busy="true">Loading…</p>
        ) : keys.length === 0 ? (
          <Empty title="No API Keys">
            Make one below for a script or tool that works with this tenant.
          </Empty>
        ) : (
          <TableWrap label="API keys">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Access</th>
                  <th scope="col">Expires</th>
                  <th scope="col">Last Used</th>
                  {!readOnly && <th scope="col">Actions</th>}
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id}>
                    <td>{k.name}</td>
                    <td>{keyRoleLabels[k.role] ?? roleLabel(k.role)}</td>
                    <td>{formatDateTime(k.expiresAt)}</td>
                    <td>{k.lastUsed ? <Ago at={k.lastUsed} /> : "Never"}</td>
                    {!readOnly && (
                      <td>
                        <button type="button" onClick={() => void revoke(k)}>
                          Revoke
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {!readOnly && (
          <form onSubmit={create} className="tenancy-key-form">
            <h3>New API Key</h3>
            <fieldset disabled={busy}>
              <Field label="Name">
                <input name="name" required maxLength={80} />
              </Field>
              <Field label="Access">
                <select name="role" defaultValue="viewer">
                  {keyRoles
                    .filter((r) => r === "viewer" || canChange)
                    .map((r) => (
                      <option key={r} value={r}>
                        {keyRoleLabels[r]}
                      </option>
                    ))}
                </select>
              </Field>
              <Field label="Expires after (days)" hint="1 to 365." keepHint>
                <input
                  name="days"
                  type="number"
                  min={1}
                  max={365}
                  defaultValue={30}
                  required
                />
              </Field>
              <div className="form-actions">
                <button className="primary">
                  <KeyRound size={16} aria-hidden="true" /> Create Key
                </button>
              </div>
            </fieldset>
          </form>
        )}
      </section>
      <section className="panel tenancy-panel" aria-labelledby="ai-tools">
        <h2 id="ai-tools">AI Tools</h2>
        <p className="muted">
          An AI tool that speaks MCP can work with this tenant. Give it this
          address and one of the keys above as a bearer token. A Read Only key
          lets it look; a Read and Change key also lets it start, stop, restart
          and deploy.
        </p>
        <CopyValue label="MCP address" value={location.origin + "/api/mcp"} />
      </section>
    </>
  );
}

const hideableRoles = ["operator", "billing", "viewer"] as const;

/** SectionsPanel lets Tenant Owners and Admins choose which sections each
 * role sees in this tenant. Hiding is a view choice, not a permission. */
export function SectionsPanel({
  readOnly,
  onSaved,
}: {
  readOnly: boolean;
  onSaved: () => void;
}) {
  const [data, setData] = useState<TenantSections | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<TenantSections>("/tenant/sections")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const roles: Record<string, string[]> = {};
    for (const role of hideableRoles)
      roles[role] = (data?.catalog ?? [])
        .filter((s) => !s.fixed && !s.managers)
        .filter((s) => f.get(`${role}:${s.key}`) !== "on")
        .map((s) => s.key);
    setBusy(true);
    setSaved(false);
    try {
      setData(await api<TenantSections>("/tenant/sections", "PUT", { roles }));
      setError("");
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const choosable = data.catalog.filter((s) => !s.fixed && !s.managers);
  return (
    <section className="panel tenancy-panel" aria-labelledby="sections-title">
      <PanelTitle id="sections-title">Sections</PanelTitle>
      <p className="help-text">
        Choose what each role sees in this tenant. Tenant Owners and Admins see
        every section. Hiding a section tidies the view; it does not take away
        what the role may do.
      </p>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {saved && (
          <div className="success" role="status">
            Saved. Members see the change when they next open this page.
          </div>
        )}
        <fieldset disabled={readOnly || busy}>
          <TableWrap label="Sections by role">
            <table>
              <thead>
                <tr>
                  <th scope="col">Section</th>
                  {hideableRoles.map((r) => (
                    <th scope="col" key={r}>
                      {roleLabel(r)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {choosable.map((s) => (
                  <tr key={s.key}>
                    <th scope="row">{s.label}</th>
                    {hideableRoles.map((r) => (
                      <td key={r}>
                        <label className="check">
                          <input
                            type="checkbox"
                            name={`${r}:${s.key}`}
                            defaultChecked={!data.roles[r]?.includes(s.key)}
                          />{" "}
                          Shown
                        </label>
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <p className="help-text">
            Always shown: {fixedLabels(data.catalog)}. Only for Tenant Owners
            and Admins: {managerLabels(data.catalog)}.
          </p>
          <div className="form-actions">
            <button className="primary">Save Sections</button>
          </div>
        </fieldset>
      </form>
    </section>
  );
}

const fixedLabels = (c: TenantSection[]) =>
  c
    .filter((s) => s.fixed)
    .map((s) => s.label)
    .join(", ");
const managerLabels = (c: TenantSection[]) =>
  c
    .filter((s) => s.managers && !s.fixed)
    .map((s) => s.label)
    .join(", ");

/** PlatformSectionsPanel is the Sections tab of the Tenants page: platform
 * staff withhold sections from a tenant, which closes them there for
 * everyone, owners included. */
export function PlatformSectionsPanel({
  base,
  readOnly,
}: {
  base: string;
  readOnly: boolean;
}) {
  const [data, setData] = useState<PlatformSections | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<PlatformSections>(base + "/sections")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [base]);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const withheld = (data?.catalog ?? [])
      .filter((s) => !s.fixed && f.get(s.key) !== "on")
      .map((s) => s.key);
    setBusy(true);
    setSaved(false);
    try {
      setData(
        await api<PlatformSections>(base + "/sections", "PUT", { withheld }),
      );
      setError("");
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  return (
    <section className="panel tenancy-panel" aria-labelledby="psections-title">
      <PanelTitle id="psections-title">Sections</PanelTitle>
      <p className="help-text">
        Sections this tenant may use. A withheld section is closed for all its
        members: its pages and its API answer as if it did not exist.
      </p>
      <form onSubmit={submit} key={data.withheld.join(",")}>
        <ErrorBox error={error} />
        {saved && (
          <div className="success" role="status">
            Saved. It applies from each member&apos;s next click.
          </div>
        )}
        <fieldset disabled={readOnly || busy}>
          <legend className="sr-only">Sections this tenant may use</legend>
          <ul className="tenancy-section-list">
            {data.catalog.map((s) => (
              <li key={s.key}>
                <label className="check">
                  <input
                    type="checkbox"
                    name={s.key}
                    disabled={s.fixed}
                    defaultChecked={!data.withheld.includes(s.key)}
                  />{" "}
                  {s.label}
                </label>{" "}
                {s.fixed ? (
                  <Status tone="neutral">Always On</Status>
                ) : data.withheld.includes(s.key) ? (
                  <Status tone="warn">Withheld</Status>
                ) : null}
              </li>
            ))}
          </ul>
          <div className="form-actions">
            <button className="primary">Save Sections</button>
          </div>
        </fieldset>
      </form>
    </section>
  );
}
