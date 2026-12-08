// Credentials (Automation v2): connection resources of the credential types
// that Flow nodes pick and Core adds to their requests at egress, only for
// each one's allowed hosts (docs/CREDENTIALS.md). OAuth2 Credentials sign
// in through a popup; Core keeps and refreshes the tokens, and the page
// never receives them. Everything here live-updates.
import { useCallback, useEffect, useMemo, useState } from "react";
import { Copy, KeyRound, LogIn, Search, Unplug } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import type { Folder, Workspace } from "../workspaces/shared";
import {
  Inspector,
  type ConnectionResource,
  type ResourceType,
} from "./Connections";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type CredentialStatus =
  "ready" | "connected" | "not_connected" | "reconnect";
export type Credential = ConnectionResource & {
  allowedHosts: string[];
  status: CredentialStatus;
  error: string;
  scope: string;
  expiresAt: string | null;
  connectedBy: string;
  connectedAt: string | null;
  refreshedAt: string | null;
  uses: number;
  lastUsedAt: string | null;
  lastUsedIn: string;
};
type CredentialList = { redirectUrl: string; credentials: Credential[] };

const statusLabel: Record<CredentialStatus, [string, Tone]> = {
  ready: ["Ready", "good"],
  connected: ["Connected", "good"],
  not_connected: ["Not Connected", "neutral"],
  reconnect: ["Reconnect Needed", "warn"],
};

export function CredentialBadge({ status }: { status: CredentialStatus }) {
  const [label, tone] = statusLabel[status] ?? [status, "unknown"];
  return <Status tone={tone}>{label}</Status>;
}

/** useCredentials lists a workspace's Credentials, kept live. */
export function useCredentials(workspaceId: string, types?: string[]) {
  const [list, setList] = useState<CredentialList | null>(null),
    [error, setError] = useState("");
  const query =
    "?workspaceId=" +
    encodeURIComponent(workspaceId) +
    (types?.length ? "&types=" + encodeURIComponent(types.join(",")) : "");
  const load = useCallback(async () => {
    try {
      setList(await api<CredentialList>("/credentials" + query));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [query]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/credentials", "api:/connection-resources"], load);
  return { list, error, load };
}

// copyText copies, or selects the text when the clipboard is refused.
async function copyText(text: string, field: HTMLInputElement | null) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    field?.select();
  }
}

// Connection is an OAuth2 Credential's sign-in state and controls.
function Connection({
  credential,
  redirectUrl,
  onChange,
}: {
  credential: Credential;
  redirectUrl: string;
  onChange: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [copied, setCopied] = useState(false);
  const code = credential.value.grant !== "client_credentials";
  const edit = credential.access === "edit";
  // The callback page tells its opener when it is done; the list also
  // live-updates, so this only makes it quicker.
  useEffect(() => {
    function done(e: MessageEvent) {
      if (
        e.origin === window.location.origin &&
        e.data?.type === "wmi-oauth" &&
        e.data.credential === credential.id
      )
        onChange();
    }
    window.addEventListener("message", done);
    return () => window.removeEventListener("message", done);
  }, [credential.id, onChange]);
  async function connect() {
    setBusy(true);
    // Opened at once, inside the click, so popup blockers allow it.
    const popup = window.open("", "wmi-oauth", "popup,width=520,height=720");
    try {
      const { url } = await api<{ url: string }>(
        `/credentials/${credential.id}/oauth/start`,
        "POST",
      );
      if (popup) popup.location.href = url;
      else window.location.href = url;
      setError("");
    } catch (e) {
      popup?.close();
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function disconnect() {
    setBusy(true);
    try {
      await api(`/credentials/${credential.id}/oauth/disconnect`, "POST");
      setError("");
      onChange();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="cr-connection" aria-label="Connection">
      <h3>Connection</h3>
      <ErrorBox error={error} />
      <CredentialBadge status={credential.status} />
      {credential.status === "reconnect" && credential.error && (
        <p className="muted small">{credential.error}</p>
      )}
      {!code && (
        <HelpTip doc="connections" className="muted small">
          Client Credentials needs no sign-in: Core gets a token when the
          credential is used.
        </HelpTip>
      )}
      {code && credential.status !== "not_connected" && (
        <Facts
          items={[
            ["Connected by", credential.connectedBy || undefined],
            [
              "Connected",
              credential.connectedAt ? (
                <Ago key="c" at={credential.connectedAt} />
              ) : undefined,
            ],
            [
              "Access token",
              credential.expiresAt
                ? new Date(credential.expiresAt) > new Date()
                  ? "Expires " + formatDateTime(credential.expiresAt)
                  : "Expired; refreshed on next use"
                : undefined,
            ],
            [
              "Refreshed",
              credential.refreshedAt ? (
                <Ago key="r" at={credential.refreshedAt} />
              ) : undefined,
            ],
            ["Granted scopes", credential.scope || undefined],
          ]}
        />
      )}
      {code && (
        <div className="cr-redirect">
          <label htmlFor={"redirect-" + credential.id}>Redirect URL</label>
          {redirectUrl ? (
            <div className="cr-copy">
              <input
                id={"redirect-" + credential.id}
                readOnly
                value={redirectUrl}
                onFocus={(e) => e.target.select()}
              />
              <button
                type="button"
                onClick={() =>
                  void copyText(
                    redirectUrl,
                    document.getElementById(
                      "redirect-" + credential.id,
                    ) as HTMLInputElement,
                  ).then(() => setCopied(true))
                }
              >
                <Copy size={16} />
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          ) : (
            <p className="muted small">
              Set Core's public URL under Settings → Authentication first;
              providers return to it.
            </p>
          )}
          <small className="muted">Register this at the provider.</small>
        </div>
      )}
      {code && edit && (
        <div className="cr-actions">
          <button
            type="button"
            className={credential.status === "connected" ? "" : "primary"}
            disabled={busy || !redirectUrl}
            onClick={() => void connect()}
          >
            <LogIn size={16} />
            {credential.status === "not_connected" ? "Connect" : "Reconnect"}
          </button>
          {credential.status !== "not_connected" && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void disconnect()}
            >
              <Unplug size={16} />
              Disconnect
            </button>
          )}
        </div>
      )}
    </section>
  );
}

// Usage is when and how often runs used a Credential.
function Usage({ credential }: { credential: Credential }) {
  return (
    <section className="cr-usage" aria-label="Usage">
      <h3>Usage</h3>
      <Facts
        items={[
          [
            "Allowed hosts",
            <span key="h" className="cr-hosts">
              {credential.allowedHosts.map((h) => (
                <code key={h}>{h}</code>
              ))}
            </span>,
          ],
          [
            "Last used",
            credential.lastUsedAt ? (
              <span key="u">
                <Ago at={credential.lastUsedAt} />
                {credential.lastUsedIn && ` in ${credential.lastUsedIn}`}
              </span>
            ) : (
              "Never"
            ),
          ],
          ["Uses", credential.uses.toLocaleString()],
        ]}
      />
    </section>
  );
}

/** CredentialsTab is the Credentials tab of Connections. */
export function CredentialsTab({
  workspace,
  types,
  folders,
  develop,
  selected,
  onSelect,
}: {
  workspace: Workspace;
  types: ResourceType[];
  folders: Folder[];
  develop: boolean;
  selected: string | null | undefined;
  onSelect: (id: string | null | undefined) => void;
}) {
  const credentialTypes = useMemo(
    () => types.filter((t) => t.credential),
    [types],
  );
  const { list, error, load } = useCredentials(workspace.id);
  const [filter, setFilter] = useState("");
  const typeTitle = (n: string) =>
    credentialTypes.find((t) => t.name === n)?.title ?? n;
  const credentials = list?.credentials ?? [];
  const shown = credentials.filter(
    (c) =>
      !filter ||
      (c.name + " " + c.description + " " + c.allowedHosts.join(" "))
        .toLowerCase()
        .includes(filter.toLowerCase()),
  );
  const current =
    selected === null
      ? null
      : (credentials.find((c) => c.id === selected) ?? undefined);
  return (
    <div
      className={
        "cn-layout" + (selected !== undefined ? " with-inspector" : "")
      }
    >
      <Panel title="Credentials" flush>
        <ErrorBox error={error} />
        <div className="cn-filters">
          <label className="cn-search">
            <Search size={16} aria-hidden="true" />
            <input
              type="search"
              aria-label="Search credentials"
              placeholder="Search names, descriptions and hosts"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </label>
        </div>
        {list && credentials.length === 0 ? (
          <Empty
            title="No Credentials Yet"
            action={
              develop ? (
                <button type="button" onClick={() => onSelect(null)}>
                  New Credential
                </button>
              ) : undefined
            }
          >
            {develop ? (
              <HelpTip as="span" doc="connections">
                Add an API key, token or OAuth2 sign-in once; Flow nodes use it
                without seeing it.
              </HelpTip>
            ) : (
              "Developers and workspace admins add credentials here."
            )}
          </Empty>
        ) : list && shown.length === 0 ? (
          <p className="muted cn-none">No credentials match.</p>
        ) : (
          <TableWrap className="flush">
            <table aria-label="Credentials">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Type</th>
                  <th>Allowed Hosts</th>
                  <th>Status</th>
                  <th>Last Used</th>
                  <th className="num">Uses</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((c) => (
                  <tr
                    key={c.id}
                    aria-selected={c.id === selected}
                    className={c.id === selected ? "selected" : ""}
                  >
                    <th scope="row">
                      <button
                        className="text-button row-link"
                        onClick={() => onSelect(c.id)}
                      >
                        {c.name}
                      </button>
                      {c.description && (
                        <small className="muted">{c.description}</small>
                      )}
                    </th>
                    <td>
                      <span className="kind-tag">{typeTitle(c.type)}</span>
                    </td>
                    <td>
                      <span className="cr-hosts">
                        {c.allowedHosts.map((h) => (
                          <code key={h}>{h}</code>
                        ))}
                      </span>
                    </td>
                    <td>
                      <CredentialBadge status={c.status} />
                    </td>
                    <td>
                      {c.lastUsedAt ? <Ago at={c.lastUsedAt} /> : "Never"}
                    </td>
                    <td className="num">{c.uses.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {selected !== undefined && current !== undefined && (
        <Inspector
          key={selected ?? "new"}
          noun="Credential"
          workspace={workspace}
          resource={current}
          types={credentialTypes}
          folders={folders}
          onClose={() => onSelect(undefined)}
          onSaved={(r) => {
            onSelect(r ? r.id : undefined);
            void load();
          }}
          extra={
            current && (
              <>
                {(current.type === "oauth2" ||
                  credentialTypes.find((t) => t.name === current.type)?.kind ===
                    "oauth2") && (
                  <Connection
                    credential={current}
                    redirectUrl={list?.redirectUrl ?? ""}
                    onChange={() => void load()}
                  />
                )}
                <Usage credential={current} />
              </>
            )
          }
        />
      )}
    </div>
  );
}

/**
 * CredentialPicker chooses a Credential in a node's Settings: those the
 * person may use, of the types the node accepts, with their status. It
 * holds the Credential's ID only.
 */
export function CredentialPicker({
  workspaceId,
  types,
  value,
  onChange,
  onNew,
  onEdit,
  id = "credential",
  label = "Credential",
}: {
  workspaceId: string;
  types?: string[];
  value: string;
  onChange: (id: string) => void;
  onNew?: () => void;
  onEdit?: (id: string) => void;
  id?: string;
  label?: string;
}) {
  const { list, error } = useCredentials(workspaceId, types);
  const usable = (list?.credentials ?? []).filter((c) => c.access !== "read");
  const chosen = usable.find((c) => c.id === value);
  const missing = value !== "" && list !== null && !chosen;
  return (
    <div className="field cr-picker">
      <label htmlFor={id}>
        <span className="field-label">
          <KeyRound size={14} aria-hidden="true" />
          {label}
        </span>
      </label>
      <div className="cr-picker-row">
        <select
          id={id}
          value={missing ? "" : value}
          onChange={(e) => {
            if (e.target.value === "\u0000new") onNew?.();
            else onChange(e.target.value);
          }}
        >
          <option value="">{list ? "Choose a credential" : "Loading…"}</option>
          {usable.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name} · {statusLabel[c.status]?.[0] ?? c.status}
            </option>
          ))}
          {onNew && <option value={"\u0000new"}>New Credential…</option>}
        </select>
        {chosen && onEdit && (
          <button type="button" onClick={() => onEdit(chosen.id)}>
            Edit
          </button>
        )}
      </div>
      {chosen && <CredentialBadge status={chosen.status} />}
      {missing && (
        <small className="status-text bad">
          The chosen credential is gone, or you may not use it.
        </small>
      )}
      {error && <small className="status-text bad">{error}</small>}
      <HelpTip as="small" doc="connections" className="muted">
        Core adds it to this node's requests; the node never sees its secrets.
      </HelpTip>
    </div>
  );
}
