import { useEffect, useState, type FormEvent } from "react";
import {
  Pencil,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Undo2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { PangolinInventory } from "./Inventory";
import { PangolinRecoveries } from "./Recoveries";
import { ProtectPangolin } from "./Protect";
import { PangolinEvents } from "./Events";

export type Check = { name: string; state: string; detail: string };
export type TestResult = {
  ok: boolean;
  org: string;
  checks: Check[];
  warning: string;
  at: string;
};
export type Capability = {
  name: string;
  label: string;
  state: string;
  detail: string;
};
export type Profile = {
  api: string;
  routes: string;
  edition: string;
  editionBasis: string;
  capabilities: Capability[];
  at: string;
};
type Operation = {
  id: string;
  kind: string;
  subject: string;
  state: string;
  steps: { action: string; object: string; id: string; undone: boolean }[];
  error: string;
  actor: string;
  startedAt: string;
};
export type Connection = {
  id: string;
  name: string;
  url: string;
  dashboardUrl: string;
  orgId: string;
  keyKind: "org" | "root";
  keyValue: string;
  keySaved: boolean;
  serverWide: boolean;
  privateCa: boolean;
  version: number;
  testedAt: string | null;
  test: TestResult | null;
  error: string;
  profile: Profile | null;
};

export const tone = (state: string) =>
  state === "ok" || state === "available"
    ? "good"
    : state === "denied" || state === "failed"
      ? "bad"
      : "warn";

// Pangolin connects organizations through Pangolin's Integration API.
// Pangolin owns routing, tunnels and access; WeManageIt reads and, where
// allowed, changes them for the workloads it manages.
export default function Pangolin() {
  const [items, setItems] = useState<Connection[] | null>(null),
    [selected, setSelected] = useState(""),
    [editing, setEditing] = useState<Connection | null | undefined>(undefined),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load(select?: string) {
    try {
      const list = await api<Connection[]>("/pangolin/connections");
      setItems(list);
      const keep = select ?? selected;
      setSelected(list.some((c) => c.id === keep) ? keep : (list[0]?.id ?? ""));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  const current = items?.find((c) => c.id === selected);
  async function test() {
    if (!current) return;
    setBusy(true);
    try {
      await api(`/pangolin/connections/${current.id}/test`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void load();
    }
  }
  async function capabilities() {
    if (!current) return;
    setBusy(true);
    try {
      await api(`/pangolin/connections/${current.id}/capabilities`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void load();
    }
  }
  async function remove() {
    if (!current) return;
    if (!confirm(`Remove ${current.name}? Nothing changes in Pangolin.`))
      return;
    try {
      await api(`/pangolin/connections/${current.id}`, "DELETE");
      setSelected("");
      void load("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <SectionTitle
        eyebrow="INTEGRATIONS"
        title="Pangolin"
        description="Pangolin organizations reached through the Integration API. Pangolin owns routing, tunnels and access; WeManageIt links them to your workloads."
      />
      <ErrorBox error={error} />
      <div className="toolbar">
        {items && items.length > 0 && (
          <select
            aria-label="Connection"
            value={selected}
            onChange={(e) => setSelected(e.target.value)}
          >
            {items.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        )}
        {current && (
          <>
            <button disabled={busy} onClick={() => void test()}>
              <ShieldCheck size={16} />
              {busy ? "Testing…" : "Test connection"}
            </button>
            <button
              className="icon-button"
              aria-label={"Edit " + current.name}
              onClick={() => setEditing(current)}
            >
              <Pencil size={16} />
            </button>
            <button
              className="icon-button"
              aria-label={"Delete " + current.name}
              onClick={() => void remove()}
            >
              <Trash2 size={16} />
            </button>
          </>
        )}
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add connection
        </button>
      </div>
      {items && items.length === 0 && (
        <Empty title="No Pangolin connections yet">
          Add an organization with an API key from Pangolin's Organization → API
          Keys. Testing a connection only reads.
        </Empty>
      )}
      {current && (
        <section className="panel" aria-label="Connection">
          <dl>
            <dt>Integration API</dt>
            <dd className="mono">{current.url}</dd>
            <dt>Organization</dt>
            <dd className="mono">{current.orgId}</dd>
            <dt>Key</dt>
            <dd>
              {current.keyKind === "root"
                ? "Root key, server-wide operations allowed"
                : "Organization key"}
              {current.keyValue
                ? ` · from shared value ${current.keyValue}`
                : current.keySaved
                  ? " · saved encrypted"
                  : ""}
              {current.privateCa && " · private CA"}
            </dd>
          </dl>
          {current.test ? (
            <div aria-label="Last test">
              <p>
                <Badge tone={current.test.ok ? "good" : "bad"}>
                  {current.test.ok ? "Connected" : "Not working"}
                </Badge>{" "}
                {current.test.org && <>Organization {current.test.org} · </>}
                tested {new Date(current.test.at).toLocaleString()}
              </p>
              {current.test.warning && (
                <p className="notice" role="note">
                  {current.test.warning}
                </p>
              )}
              <ul className="update-events" aria-label="Checks">
                {current.test.checks.map((c) => (
                  <li key={c.name}>
                    <Badge tone={tone(c.state)}>{c.state}</Badge> {c.name}:{" "}
                    {c.detail}
                  </li>
                ))}
              </ul>
            </div>
          ) : (
            <p className="muted">Not tested yet.</p>
          )}
        </section>
      )}
      {current && (
        <section className="panel" aria-label="Capabilities">
          <div className="toolbar">
            <h3>Capabilities</h3>
            <button disabled={busy} onClick={() => void capabilities()}>
              <RefreshCw size={16} />
              Check capabilities
            </button>
          </div>
          {current.profile ? (
            <>
              <p>
                Integration API {current.profile.api},{" "}
                {current.profile.routes === "resource"
                  ? "older /resource routes"
                  : "/public-resource routes"}{" "}
                · {current.profile.edition} edition (
                {current.profile.editionBasis})
              </p>
              <ul className="update-events">
                {current.profile.capabilities.map((c) => (
                  <li key={c.name}>
                    <Badge tone={tone(c.state)}>{c.state}</Badge> {c.label}
                    {c.state !== "available" && <>: {c.detail}</>}
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <p className="muted">Checked after a successful connection test.</p>
          )}
        </section>
      )}
      {current && <PangolinInventory connectionId={current.id} />}
      {current && <PangolinRecoveries connectionId={current.id} />}
      {current && <PangolinEvents connectionId={current.id} />}
      {current && <ProtectPangolin connectionId={current.id} />}
      {current && <Operations connectionId={current.id} />}
      {editing !== undefined && (
        <Editor
          connection={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(id) => {
            setEditing(undefined);
            void load(id);
          }}
        />
      )}
    </>
  );
}

function Operations({ connectionId }: { connectionId: string }) {
  const [items, setItems] = useState<Operation[]>([]),
    [error, setError] = useState("");
  async function load() {
    try {
      setItems(
        await api<Operation[]>(
          `/pangolin/connections/${connectionId}/operations`,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [connectionId]);
  async function undo(op: Operation) {
    if (!confirm("Remove what this operation created in Pangolin?")) return;
    try {
      await api(`/pangolin/operations/${op.id}/undo`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void load();
  }
  if (items.length === 0 && !error) return null;
  return (
    <section className="panel" aria-label="Operations">
      <h3>Operations</h3>
      <ErrorBox error={error} />
      <ul className="update-events">
        {items.map((op) => (
          <li key={op.id}>
            <Badge
              tone={
                op.state === "done" || op.state === "undone"
                  ? "good"
                  : op.state === "running"
                    ? "neutral"
                    : "bad"
              }
            >
              {op.state}
            </Badge>{" "}
            {op.kind} {op.subject} · {op.actor} ·{" "}
            {new Date(op.startedAt).toLocaleString()}
            {op.error && <> · {op.error}</>}
            <ul>
              {op.steps.map((s, i) => (
                <li key={i}>
                  {s.action} {s.object} {s.id}
                  {s.undone && " (removed)"}
                </li>
              ))}
            </ul>
            {(op.state === "failed" || op.state === "interrupted") &&
              op.steps.some((s) => !s.undone) && (
                <button onClick={() => void undo(op)}>
                  <Undo2 size={16} />
                  Undo
                </button>
              )}
          </li>
        ))}
      </ul>
    </section>
  );
}

function Editor({
  connection,
  onClose,
  onSaved,
}: {
  connection: Connection | null;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(connection?.name ?? ""),
    [url, setUrl] = useState(connection?.url ?? ""),
    [dashboardUrl, setDashboardUrl] = useState(connection?.dashboardUrl ?? ""),
    [orgId, setOrgId] = useState(connection?.orgId ?? ""),
    [keyKind, setKeyKind] = useState(connection?.keyKind ?? "org"),
    [source, setSource] = useState(connection?.keyValue ? "shared" : "key"),
    [apiKey, setApiKey] = useState(""),
    [keyValue, setKeyValue] = useState(connection?.keyValue ?? ""),
    [caPem, setCaPem] = useState(""),
    [clearCa, setClearCa] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        url,
        dashboardUrl,
        orgId,
        keyKind,
        serverWide: keyKind === "root",
        apiKey: source === "key" ? apiKey : "",
        keyValue: source === "shared" ? keyValue : "",
        caPem,
        clearCa,
        version: connection?.version ?? 0,
      };
      const res = connection
        ? await api<{ id: string }>(
            `/pangolin/connections/${connection.id}`,
            "PUT",
            body,
          )
        : await api<{ id: string }>("/pangolin/connections", "POST", body);
      onSaved(res.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        connection ? "Edit " + connection.name : "Add a Pangolin connection"
      }
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          In Pangolin, open the organization's API Keys and create a key with
          only the permissions WeManageIt needs: reading sites, resources,
          targets and domains to start. The key is shown once; it is saved
          encrypted and never shown again.
        </p>
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Integration API address"
          hint="Such as https://api.pangolin.example.com/v1, or https://api.pangolin.net/v1 for Pangolin Cloud."
        >
          <input
            className="mono"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Organization ID"
          hint="As it appears in Pangolin's address, such as acme."
        >
          <input
            className="mono"
            value={orgId}
            onChange={(e) => setOrgId(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Dashboard address"
          hint="Optional, for Open in Pangolin links, such as https://pangolin.example.com."
        >
          <input
            className="mono"
            value={dashboardUrl}
            onChange={(e) => setDashboardUrl(e.target.value)}
          />
        </Field>
        <Field
          label="Key scope"
          hint="An organization key is limited to this organization. A root key (self-hosted only) reaches every organization."
        >
          <select
            value={keyKind}
            onChange={(e) => setKeyKind(e.target.value as "org" | "root")}
          >
            <option value="org">Organization key</option>
            <option value="root">
              Root key — allow server-wide operations
            </option>
          </select>
        </Field>
        <Field label="Key from">
          <select value={source} onChange={(e) => setSource(e.target.value)}>
            <option value="key">Enter the key</option>
            <option value="shared">A shared value</option>
          </select>
        </Field>
        {source === "key" ? (
          <Field label="API key">
            <input
              type="password"
              autoComplete="new-password"
              value={apiKey}
              placeholder={
                connection?.keySaved ? "Saved · leave empty to keep" : ""
              }
              onChange={(e) => setApiKey(e.target.value)}
              required={!connection?.keySaved}
            />
          </Field>
        ) : (
          <Field label="Shared value" hint="The name of a secret shared value.">
            <input
              className="mono"
              value={keyValue}
              onChange={(e) => setKeyValue(e.target.value)}
              required
            />
          </Field>
        )}
        <Field
          label="CA certificate"
          hint={
            connection?.privateCa
              ? "A CA is pinned; leave empty to keep it, or paste one to replace it."
              : "PEM, for a Pangolin with a private CA. Empty: trust public certificates."
          }
        >
          <textarea
            className="mono"
            rows={3}
            value={caPem}
            onChange={(e) => setCaPem(e.target.value)}
          />
        </Field>
        {connection?.privateCa && (
          <label className="check">
            <input
              type="checkbox"
              checked={clearCa}
              onChange={(e) => setClearCa(e.target.checked)}
            />
            Remove the pinned CA and trust public certificates
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
