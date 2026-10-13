import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Globe, Link2, Mail, Plus, Search, Settings2 } from "lucide-react";
import "./mailcow.css";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal, SectionTitle } from "../../components/ui";
import { Panel, Status, Tabs } from "../../components/workspace";
import {
  base,
  readLocation,
  str,
  writeLocation,
  type Catalog,
  type Ctx,
  type Row,
  type Server,
} from "./shared";
import { KindSection, SubNav } from "./ResourceView";
import { Links } from "./Links";
import {
  DnsCheck,
  LogsSection,
  OverviewSection,
  ToolsSection,
} from "./Sections";
import { sections } from "./manifest";

// Mailcow manages mailcow servers through mailcow's API. The plugin's
// manifest declares its sections; this page draws the tab bar like every
// other page and each section's content from the shared views.
export default function Mailcow() {
  const start = readLocation();
  const [servers, setServers] = useState<Server[] | null>(null),
    [selected, setSelected] = useState(start.server),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [section, setSection] = useState(start.section || "overview"),
    [sub, setSub] = useState(start.sub),
    [query, setQuery] = useState(start.query),
    [domains, setDomains] = useState<string[]>([]),
    [mailboxes, setMailboxes] = useState<string[]>([]),
    [settings, setSettings] = useState<Server | null | undefined>(undefined),
    [dns, setDns] = useState(""),
    [error, setError] = useState("");
  async function load(pick = "") {
    try {
      const list = await api<Server[]>("/mailcow");
      setServers(list);
      setSelected(
        (s) => pick || (list.some((x) => x.id === s) ? s : (list[0]?.id ?? "")),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Catalog>("/mailcow/kinds")
      .then(setCatalog)
      .catch((e) => setError(message(e)));
  }, []);
  const server = servers?.find((s) => s.id === selected);
  const ready = !!server?.checkedAt;
  function refreshNames() {
    if (!server || !ready) return;
    void api<Row[]>(`${base(server)}/resources/domain`)
      .then((r) =>
        setDomains(
          r
            .map((d) => str(d.domain_name))
            .filter(Boolean)
            .sort(),
        ),
      )
      .catch(() => setDomains([]));
    void api<Row[]>(`${base(server)}/resources/mailbox`)
      .then((r) =>
        setMailboxes(
          r
            .map((m) => str(m.username))
            .filter(Boolean)
            .sort(),
        ),
      )
      .catch(() => setMailboxes([]));
  }
  useEffect(refreshNames, [server?.id, ready]);
  const current = sections.find((s) => s.id === section) ?? sections[0];
  const activeSub =
    current.subs.find((s) => s.id === sub)?.id ?? current.subs[0]?.id ?? "";
  // The location carries the section, sub-section, search and server, so
  // links survive a refresh and can be shared.
  useEffect(() => {
    writeLocation(
      current.id,
      activeSub === current.subs[0]?.id ? "" : activeSub,
      query,
      servers && servers.length > 1 ? selected : "",
    );
  }, [current.id, activeSub, query, selected, servers?.length]);
  const kinds = useMemo(
    () => new Map((catalog?.kinds ?? []).map((k) => [k.id, k])),
    [catalog],
  );
  function open(id: string, q = "") {
    setSection(id);
    setSub("");
    setQuery(q);
  }
  const ctx: Ctx | null =
    server && catalog
      ? { server, catalog, domains, mailboxes, query, setQuery, refreshNames }
      : null;
  function content(c: Ctx) {
    switch (current.id) {
      case "overview":
        return <OverviewSection ctx={c} open={open} />;
      case "links":
        return <Links ctx={c} />;
      case "logs":
        return <LogsSection ctx={c} />;
      case "tools":
        return <ToolsSection ctx={c} tool={activeSub} />;
    }
    const kind = kinds.get(activeSub);
    if (!kind)
      return <p className="muted">mailcow's catalog has no {activeSub}.</p>;
    return <KindSection key={kind.id} ctx={c} kind={kind} />;
  }
  return (
    <div className="mailcow-page">
      <SectionTitle
        eyebrow="INTEGRATIONS"
        title="Mailcow"
        description="Domains, mailboxes, aliases, routing, quarantine, the mail queue, logs and security settings of mailcow servers, through mailcow's API, and mailboxes linked to a master mailbox."
        action={
          <div className="toolbar">
            {servers && servers.length > 1 && (
              <select
                aria-label="mailcow server"
                value={selected}
                onChange={(e) => setSelected(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            )}
            {server && (
              <button onClick={() => setSettings(server)}>
                <Settings2 size={16} />
                Settings
              </button>
            )}
            {servers && servers.length > 0 && (
              <button
                className="icon-button"
                aria-label="Add a mailcow server"
                onClick={() => setSettings(null)}
              >
                <Plus size={16} />
              </button>
            )}
          </div>
        }
      />
      <ErrorBox error={error} />
      {servers && (!server || !ready) && (
        <Setup server={server ?? null} onSaved={(id) => void load(id)} />
      )}
      {ctx && ready && (
        <>
          {server.error && (
            <p className="notice" role="note">
              The last connection test failed: {server.error}
            </p>
          )}
          <Tabs
            label="Mailcow sections"
            tabs={sections.map((s) => ({
              id: s.id,
              label: s.title,
              badge:
                s.id === "links" && server.links ? server.links : undefined,
            }))}
            active={current.id}
            onChange={(id) => open(id)}
          >
            <div className="mailcow-bar">
              {current.subs.length > 1 && (
                <SubNav
                  label={current.title + " sections"}
                  items={current.subs.map((s) => ({
                    id: s.id,
                    title: kinds.get(s.id)?.title ?? s.title ?? s.id,
                  }))}
                  active={activeSub}
                  onChange={setSub}
                />
              )}
              {current.search && (
                <label className="mailcow-search">
                  <Search size={16} aria-hidden="true" />
                  <span className="sr-only">Search</span>
                  <input
                    type="search"
                    placeholder="Search"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                </label>
              )}
              {current.id === "domains" &&
                activeSub === "domain" &&
                domains.length > 0 && (
                  <button onClick={() => setDns(domains[0])}>
                    <Globe size={16} />
                    Check DNS
                  </button>
                )}
              {current.id === "mailboxes" && (
                <button onClick={() => open("links")}>
                  <Link2 size={16} />
                  Linked mailboxes
                </button>
              )}
            </div>
            {content(ctx)}
          </Tabs>
        </>
      )}
      {settings !== undefined && (
        <Modal
          title={
            settings ? "Settings · " + settings.name : "Add a mailcow server"
          }
          onClose={() => setSettings(undefined)}
          wide
        >
          <ServerForm
            server={settings}
            onSaved={(id) => {
              setSettings(undefined);
              void load(id);
            }}
            onRemoved={() => {
              setSettings(undefined);
              setSelected("");
              void load();
            }}
          />
        </Modal>
      )}
      {dns && ctx && (
        <Modal title="DNS check" onClose={() => setDns("")} wide>
          <DnsCheck ctx={ctx} domain={dns} />
        </Modal>
      )}
    </div>
  );
}

// Setup shows until a server's connection test succeeds.
function Setup({
  server,
  onSaved,
}: {
  server: Server | null;
  onSaved: (id: string) => void;
}) {
  return (
    <Panel
      title={server ? "Finish setting up " + server.name : "Connect mailcow"}
      meta={<Mail size={16} aria-hidden="true" />}
    >
      <ol className="mailcow-steps">
        <li>
          In mailcow, open System → Configuration → Access → API, enable the
          read-write API, and allow WeManageIt's address (its private-network IP
          when it reaches mailcow that way).
        </li>
        <li>
          Enter mailcow's address and the API key below and test the connection.
        </li>
        <li>
          To link mailboxes to a master mailbox, choose the server that runs
          mailcow: WeManageIt runs doveadm in its Dovecot container through its
          agent.
        </li>
      </ol>
      <ServerForm server={server} onSaved={onSaved} />
    </Panel>
  );
}

type TestResult = {
  ok: boolean;
  mailcowVersion: string;
  error: string;
  dovecot: string;
};

function ServerForm({
  server,
  onSaved,
  onRemoved,
}: {
  server: Server | null;
  onSaved: (id: string) => void;
  onRemoved?: () => void;
}) {
  const [name, setName] = useState(server?.name ?? ""),
    [url, setUrl] = useState(server?.url ?? "https://"),
    [apiKey, setApiKey] = useState(""),
    [connect, setConnect] = useState(server?.connectAddress ?? ""),
    [environment, setEnvironment] = useState(server?.environmentId ?? ""),
    [dovecot, setDovecot] = useState(
      server?.dovecotService ?? "dovecot-mailcow",
    ),
    [hours, setHours] = useState(String(server?.reconcileHours ?? 24)),
    [environments, setEnvironments] = useState<Environment[]>([]),
    [test, setTest] = useState<TestResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<Environment[]>("/environments")
      .then((list) =>
        setEnvironments(list.filter((e) => e.kind !== "kubernetes")),
      )
      .catch(() => setEnvironments([]));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setTest(null);
    try {
      const body = {
        name,
        url,
        apiKey,
        connectAddress: connect,
        environmentId: environment,
        dovecotService: dovecot,
        reconcileHours: Number(hours) || 0,
        version: server?.version ?? 0,
      };
      const res = server
        ? await api<{ id: string }>(`/mailcow/${server.id}`, "PUT", body)
        : await api<{ id: string }>("/mailcow", "POST", body);
      const result = await api<TestResult>(`/mailcow/${res.id}/test`, "POST");
      setTest(result);
      setBusy(false);
      if (result.ok && (!environment || result.dovecot === "ok"))
        onSaved(res.id);
      else if (!server) onSaved(res.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function remove() {
    if (
      !server ||
      !confirm(
        `Remove ${server.name} and its ${server.links} mailbox links from WeManageIt? Nothing changes in mailcow or Dovecot.`,
      )
    )
      return;
    try {
      await api(`/mailcow/${server.id}`, "DELETE");
      onRemoved?.();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <form onSubmit={save}>
      <ErrorBox error={error} />
      <div className="mailcow-form">
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
            placeholder="MAIL01"
          />
        </Field>
        <Field
          label="Address"
          hint="mailcow's HTTPS address, such as https://mail.example.org."
        >
          <input
            className="mono"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            required
          />
        </Field>
        <Field label="API key" hint="Read-write; never shown again.">
          <input
            type="password"
            autoComplete="new-password"
            className="mono"
            value={apiKey}
            placeholder={server ? "Saved · leave empty to keep" : ""}
            onChange={(e) => setApiKey(e.target.value)}
            required={!server}
          />
        </Field>
        <Field
          label="Connect address"
          hint="Optional host or IP[:port] to reach mailcow at instead, such as its NetBird IP; the certificate is still checked for the address's name."
        >
          <input
            className="mono"
            value={connect}
            onChange={(e) => setConnect(e.target.value)}
          />
        </Field>
        <Field
          label="Server running mailcow"
          hint="Needed to link mailboxes; its agent runs doveadm in Dovecot."
        >
          <select
            value={environment}
            onChange={(e) => setEnvironment(e.target.value)}
          >
            <option value="">None (no mailbox links)</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Dovecot service"
          hint="The Compose service or container name."
        >
          <input
            className="mono"
            value={dovecot}
            onChange={(e) => setDovecot(e.target.value)}
          />
        </Field>
        <Field
          label="Reconcile links every (hours)"
          hint="0 never; links are also applied when changed."
        >
          <input
            type="number"
            min={0}
            max={168}
            value={hours}
            onChange={(e) => setHours(e.target.value)}
          />
        </Field>
      </div>
      {test && (
        <ul className="mailcow-attention" aria-label="Connection test">
          <li>
            {test.ok ? (
              <Status tone="good">
                mailcow {test.mailcowVersion} answered with a read-write key
              </Status>
            ) : (
              <Status tone="bad">{test.error}</Status>
            )}
          </li>
          {test.dovecot && (
            <li>
              {test.dovecot === "ok" ? (
                <Status tone="good">doveadm runs in {dovecot}</Status>
              ) : (
                <Status tone="bad">Dovecot: {test.dovecot}</Status>
              )}
            </li>
          )}
        </ul>
      )}
      <div className="form-actions">
        {server && onRemoved && (
          <button
            type="button"
            className="danger"
            onClick={() => void remove()}
          >
            Remove
          </button>
        )}
        <button className="primary" type="submit" disabled={busy}>
          {busy ? "Testing…" : "Save and test"}
        </button>
      </div>
    </form>
  );
}
