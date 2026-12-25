import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// The Protocols page of the File Sharing workspace (docs/FILE-SHARING.md):
// the protocol servers on Core and the File Share page's settings, after
// the approved mockup (docs/design/file-sharing/protocols.html). This
// version serves SFTP, SCP, WebDAV and FTPS, and NFS through LAN
// connectors (SMB is not available). The Anonymous Access panel has no mockup of
// its own: it is a small settings panel in the File Share Page panel's
// style.
import { AgentOptionHint } from "../../components/AgentOptionBlock";
import { useCallback, useEffect, useId, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  cidrList,
  connectorOptionText,
  connectorProblem,
  connectorProtocolLabel,
  connectorStateText,
  elsewhereLines,
  listenHost,
  listenLabel,
  type ConnectorServer,
  type FileConnector,
  type Principal,
  type Share,
  ftpsText,
  pageHostText,
  ipv4Problem,
  sameSiteProblem,
  limitProblem,
  listenProblem,
  passivePorts,
  passiveRange,
  listenerText,
  mbpsText,
  webdavText,
  type FilePage,
  type FileProtocol,
  type FileSettings,
  type HostKey,
} from "./model";
import "./fileshare.css";
import { poll } from "../../lib/poll";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

function CopyRow({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="fs-copy">
      <code>{text}</code>
      <button
        type="button"
        onClick={() =>
          void navigator.clipboard?.writeText(text).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          })
        }
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

const day = (at?: string | null) =>
  at
    ? formatDate(at, {
        day: "numeric",
        month: "short",
        year: "numeric",
      })
    : "";

export default function Protocols() {
  const [list, setList] = useState<FileProtocol[] | null>(null);
  const [page, setPage] = useState<FilePage | null>(null);
  const [settings, setSettings] = useState<FileSettings | null>(null);
  const [connectors, setConnectors] = useState<FileConnector[] | null>(null);
  const [editing, setEditing] = useState<FileConnector | "new" | null>(null);
  const [error, setError] = useState("");
  const [pageDirty, setDirty] = useState(false);
  const [anonDirty, setAnonDirty] = useState(false);
  const [ftpsDirty, setFtpsDirty] = useState(false);
  const dirty = pageDirty || anonDirty || ftpsDirty || !!editing;
  const load = useCallback(async () => {
    try {
      const [p, pg, st, cn] = await Promise.all([
        api<FileProtocol[]>("/file-protocols"),
        api<FilePage>("/file-page"),
        api<FileSettings>("/file-sharing/settings"),
        api<FileConnector[]>("/file-connectors"),
      ]);
      setList(p);
      setPage(pg);
      setSettings(st);
      setConnectors(cn);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    // Listener state (sessions, errors) changes without an event.
    return poll(() => void load(), 15000);
  }, [load]);
  const { stale } = useLive(
    [
      "api:/file-protocols",
      "api:/file-page",
      "api:/file-sharing/settings",
      "api:/file-connectors",
    ],
    load,
    { dirty: () => dirty },
  );
  const sftp = list?.find((p) => p.protocol === "sftp");
  const webdav = list?.find((p) => p.protocol === "webdav" && p.available);
  const ftps = list?.find((p) => p.protocol === "ftps" && p.available);
  const standby = (list ?? []).some((p) => p.state.role === "standby");
  return (
    <>
      <SectionTitle
        helpDoc="fileshare"
        eyebrow="FILE SHARING"
        title="Protocols"
        description="Every protocol is off until an administrator turns it on. Turning one on asks you to confirm it’s you."
        action={
          <button onClick={() => window.open("/files/", "_blank", "noopener")}>
            File Share Page
          </button>
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {standby && (
        <p className="fs-callout">
          This Core is a standby: it forwards SFTP connections to the active
          Core with the client’s address. Sessions are counted there. FTPS is
          served by the active Core only.
        </p>
      )}
      {!list || !page ? (
        <LoadingPlaceholder label="Loading protocols…" inset />
      ) : (
        <>
          {sftp && (
            <SFTPPanel
              key={sftp.version}
              p={sftp}
              onSaved={load}
              onDirty={setDirty}
              onError={setError}
            />
          )}
          {webdav && (
            <WebDAVPanel
              key={webdav.version}
              p={webdav}
              onSaved={load}
              onError={setError}
            />
          )}
          {ftps && (
            <FTPSPanel
              key={ftps.version}
              p={ftps}
              onSaved={load}
              onDirty={setFtpsDirty}
              onError={setError}
            />
          )}
          {connectors && (
            <ConnectorsPanel list={connectors} onEdit={setEditing} />
          )}
          {settings && (
            <AnonymousPanel
              key={settings.updatedAt}
              settings={settings}
              onSaved={load}
              onDirty={setAnonDirty}
              onError={setError}
            />
          )}
          <PagePanel
            key={page.title + page.helpText + page.hostname}
            page={page}
            onSaved={load}
            onDirty={setDirty}
            onError={setError}
          />
        </>
      )}
      {editing && (
        <ConnectorModal
          c={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null);
            await load();
          }}
        />
      )}
    </>
  );
}

function KeyRows({ k, label }: { k: HostKey; label?: string }) {
  return (
    <>
      {label && <p className="muted detail">{label}</p>}
      <CopyRow text={`${k.algorithm} ${k.fingerprint}`} />
      <CopyRow text={k.knownHosts} />
    </>
  );
}

function SFTPPanel({
  p,
  onSaved,
  onDirty,
  onError,
}: {
  p: FileProtocol;
  onSaved: () => Promise<void>;
  onDirty: (d: boolean) => void;
  onError: (e: string) => void;
}) {
  const [listen, setListen] = useState(p.listen || ":2222");
  const [total, setTotal] = useState(String(p.options.maxConnections));
  const [perAddress, setPerAddress] = useState(String(p.options.maxPerAddress));
  const [idle, setIdle] = useState(String(p.options.idleMinutes));
  const [scp, setScp] = useState(p.options.scp);
  const [rsa, setRsa] = useState(p.options.rsaKey);
  const [busy, setBusy] = useState(false);
  const changed =
    listen !== (p.listen || ":2222") ||
    total !== String(p.options.maxConnections) ||
    perAddress !== String(p.options.maxPerAddress) ||
    idle !== String(p.options.idleMinutes) ||
    scp !== p.options.scp ||
    rsa !== p.options.rsaKey;
  useEffect(() => onDirty(changed), [changed, onDirty]);
  const problem =
    listenProblem(listen) ||
    (!(Number(total) >= 1 && Number(perAddress) >= 1 && Number(idle) >= 1)
      ? "Connections and idle minutes must be at least 1"
      : "");
  const state = listenerText(p);
  async function save(enabled: boolean) {
    setBusy(true);
    onError("");
    try {
      await api(`/file-protocols/sftp`, "PUT", {
        enabled,
        listen: listen.trim(),
        version: p.version,
        options: {
          scp,
          rsaKey: rsa,
          maxConnections: Number(total),
          maxPerAddress: Number(perAddress),
          idleMinutes: Number(idle),
        },
      });
      onDirty(false);
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function rotate() {
    if (
      !(await confirmAction({
        title: "Rotate the SSH Host Key?",
        body: "The current key keeps answering for 7 days while clients learn the new one; after that, clients that did not learn it warn about a changed key.",
        confirmLabel: "Rotate Key",
      }))
    )
      return;
    setBusy(true);
    onError("");
    try {
      await api(`/file-protocols/sftp/rotate-key`, "POST");
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="SFTP and SCP"
      meta={
        <Status tone={state.tone === "neutral" ? "unknown" : state.tone}>
          {state.text}
        </Status>
      }
      action={
        <label className="check">
          <input
            type="checkbox"
            role="switch"
            aria-label="SFTP on"
            checked={p.enabled}
            disabled={busy || (!p.enabled && !!problem)}
            onChange={(e) => void save(e.target.checked)}
          />
          <span>Turned On</span>
        </label>
      }
    >
      <div className="fs-protocol">
        <div className="fs-form">
          <div className="form-grid">
            <Field
              helpDoc="fileshare"
              label="Listen Address"
              hint="Port 2222 keeps clear of the server’s own SSH"
            >
              <input
                className="mono"
                value={listen}
                onChange={(e) => setListen(e.target.value)}
              />
            </Field>
            <Field label="Idle Timeout (Minutes)">
              <input
                type="number"
                min={1}
                max={1440}
                value={idle}
                onChange={(e) => setIdle(e.target.value)}
              />
            </Field>
            <Field label="Max Connections">
              <input
                type="number"
                min={1}
                max={10000}
                value={total}
                onChange={(e) => setTotal(e.target.value)}
              />
            </Field>
            <Field label="Per Address">
              <input
                type="number"
                min={1}
                max={1000}
                value={perAddress}
                onChange={(e) => setPerAddress(e.target.value)}
              />
            </Field>
          </div>
          <label className="fs-check">
            <input
              type="checkbox"
              checked={scp}
              onChange={(e) => setScp(e.target.checked)}
            />
            <span>
              Allow SCP
              <HelpTip as="small" doc="fileshare">
                The legacy protocol for <code>scp -O</code>. OpenSSH 9 and later
                use SFTP for scp anyway.
              </HelpTip>
            </span>
          </label>
          <label className="fs-check">
            <input
              type="checkbox"
              checked={rsa}
              onChange={(e) => setRsa(e.target.checked)}
            />
            <span>
              Offer An RSA Host Key
              <HelpTip as="small" doc="fileshare">
                For clients too old for Ed25519
              </HelpTip>
            </span>
          </label>
          {problem && changed && <p className="fs-callout">{problem}</p>}
          {changed && (
            <div>
              <Button
                busyLabel="Saving…"
                className="primary"
                disabled={busy || !!problem}
                onClick={() => save(p.enabled)}
              >
                Save
              </Button>
            </div>
          )}
        </div>
        <div className="fs-form">
          <h3>Host Key</h3>
          {!p.hostKey ? (
            <p className="muted">
              WeManageIt makes an Ed25519 host key when SFTP is first turned on.
            </p>
          ) : p.oldHostKey ? (
            <>
              <KeyRows
                k={p.oldHostKey}
                label={`Answering until ${day(p.oldHostKey.until)}:`}
              />
              <KeyRows
                k={p.hostKey}
                label="New key, announced to clients that support it, answering after that:"
              />
            </>
          ) : (
            <KeyRows k={p.hostKey} />
          )}
          {p.rsaHostKey && <KeyRows k={p.rsaHostKey} label="RSA key:" />}
          {p.hostKey && (
            <div>
              <Button
                busyLabel="Rotating…"
                disabled={busy || !!p.oldHostKey}
                onClick={() => rotate()}
              >
                Rotate Host Key
              </Button>{" "}
              <span className="muted detail">
                {p.oldHostKey
                  ? `The old key is offered until ${day(p.oldHostKey.until)}.`
                  : "The old key is offered for 7 more days."}
              </span>
            </div>
          )}
        </div>
      </div>
    </Panel>
  );
}

function WebDAVPanel({
  p,
  onSaved,
  onError,
}: {
  p: FileProtocol;
  onSaved: () => Promise<void>;
  onError: (e: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const state = webdavText(p);
  async function save(enabled: boolean) {
    setBusy(true);
    onError("");
    try {
      // Turning WebDAV on asks for step-up; api() handles it.
      await api(`/file-protocols/webdav`, "PUT", {
        enabled,
        listen: "",
        options: p.options,
        version: p.version,
      });
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="WebDAV"
      meta={
        <Status tone={state.tone === "neutral" ? "unknown" : state.tone}>
          {state.text}
        </Status>
      }
      action={
        <label className="check">
          <input
            type="checkbox"
            role="switch"
            aria-label="WebDAV on"
            checked={p.enabled}
            disabled={busy}
            onChange={(e) => void save(e.target.checked)}
          />
          <span>Turned On</span>
        </label>
      }
    >
      <div className="fs-form">
        <CopyRow text={`${location.origin}/dav/`} />
        <HelpTip doc="fileshare" className="muted detail">
          Uses Core’s HTTPS certificate and basic authentication with file
          access passwords.
        </HelpTip>
      </div>
    </Panel>
  );
}

function FTPSPanel({
  p,
  onSaved,
  onDirty,
  onError,
}: {
  p: FileProtocol;
  onSaved: () => Promise<void>;
  onDirty: (d: boolean) => void;
  onError: (e: string) => void;
}) {
  const o = p.options;
  const savedRange = passiveRange(o.passiveStart, o.passiveEnd);
  const [listen, setListen] = useState(p.listen || ":2121");
  const [implicit, setImplicit] = useState(o.implicitListen ?? "");
  const [range, setRange] = useState(savedRange);
  const [host, setHost] = useState(o.passiveHost ?? "");
  const [plain, setPlain] = useState(!!o.allowPlain);
  const [busy, setBusy] = useState(false);
  const changed =
    listen !== (p.listen || ":2121") ||
    implicit !== (o.implicitListen ?? "") ||
    range !== savedRange ||
    host !== (o.passiveHost ?? "") ||
    plain !== !!o.allowPlain;
  useEffect(() => onDirty(changed), [changed, onDirty]);
  const ports = passivePorts(range);
  const problem =
    listenProblem(listen) ||
    (implicit.trim() ? listenProblem(implicit) : "") ||
    ports.problem ||
    ipv4Problem(host);
  const state = ftpsText(p);
  async function save(enabled: boolean) {
    setBusy(true);
    onError("");
    try {
      // Turning FTPS or Plain FTP on asks for step-up; api() handles it.
      await api(`/file-protocols/ftps`, "PUT", {
        enabled,
        listen: listen.trim(),
        version: p.version,
        options: {
          ...o,
          implicitListen: implicit.trim(),
          passiveStart: ports.start,
          passiveEnd: ports.end,
          passiveHost: host.trim(),
          allowPlain: plain,
        },
      });
      onDirty(false);
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="FTPS"
      meta={
        <Status tone={state.tone === "neutral" ? "unknown" : state.tone}>
          {state.text}
        </Status>
      }
      action={
        <label className="check">
          <input
            type="checkbox"
            role="switch"
            aria-label="FTPS on"
            checked={p.enabled}
            disabled={busy || (!p.enabled && !!problem)}
            onChange={(e) => void save(e.target.checked)}
          />
          <span>Turned On</span>
        </label>
      }
    >
      <div className="fs-protocol">
        <div className="fs-form">
          <div className="form-grid">
            <Field label="Explicit TLS Port">
              <input
                className="mono"
                value={listen}
                onChange={(e) => setListen(e.target.value)}
              />
            </Field>
            <Field label="Implicit TLS Port">
              <input
                className="mono"
                value={implicit}
                placeholder="Off (990)"
                onChange={(e) => setImplicit(e.target.value)}
              />
            </Field>
            <Field label="Passive Ports">
              <input
                className="mono"
                value={range}
                onChange={(e) => setRange(e.target.value)}
              />
            </Field>
            <Field
              label="Passive Address"
              hint="The address clients connect to for data"
            >
              <input
                className="mono"
                value={host}
                placeholder="The address the client reached"
                onChange={(e) => setHost(e.target.value)}
              />
            </Field>
          </div>
          {problem && changed && <p className="fs-callout">{problem}</p>}
          {changed && (
            <div>
              <Button
                busyLabel="Saving…"
                className="primary"
                disabled={busy || !!problem}
                onClick={() => save(p.enabled)}
              >
                Save
              </Button>
            </div>
          )}
        </div>
        <div className="fs-form">
          <h3>Plain FTP</h3>
          <label className="fs-check">
            <input
              type="checkbox"
              checked={plain}
              onChange={(e) => setPlain(e.target.checked)}
            />
            <span>
              Allow Plain FTP
              <small>
                Usernames, passwords and files cross the network unencrypted.
                Never for administrators, two-factor or SSO accounts.
              </small>
            </span>
          </label>
          <p className="fs-callout bad">
            When on, plain FTP is <strong>Not Encrypted</strong>: anonymous
            read-only access only.
          </p>
        </div>
      </div>
    </Panel>
  );
}

function AnonymousPanel({
  settings,
  onSaved,
  onDirty,
  onError,
}: {
  settings: FileSettings;
  onSaved: () => Promise<void>;
  onDirty: (d: boolean) => void;
  onError: (e: string) => void;
}) {
  const [conn, setConn] = useState(String(settings.anonConnMbps));
  const [perShare, setPerShare] = useState(String(settings.anonShareMbps));
  const [sessions, setSessions] = useState(String(settings.anonSessions));
  const [busy, setBusy] = useState(false);
  const changed =
    conn !== String(settings.anonConnMbps) ||
    perShare !== String(settings.anonShareMbps) ||
    sessions !== String(settings.anonSessions);
  useEffect(() => onDirty(changed), [changed, onDirty]);
  const problem =
    limitProblem(conn, 100000) ||
    limitProblem(perShare, 100000) ||
    limitProblem(sessions, 10000);
  async function save() {
    setBusy(true);
    onError("");
    try {
      await api("/file-sharing/settings", "PUT", {
        anonConnMbps: Number(conn),
        anonShareMbps: Number(perShare),
        anonSessions: Number(sessions),
      });
      onDirty(false);
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const active = settings.anonActive;
  return (
    <Panel
      title="Anonymous Access"
      meta={`${active} Anonymous ${active === 1 ? "Connection" : "Connections"} Now`}
    >
      <SettingScope scope="instance" changed={changed} />
      <div className="fs-form">
        <div className="form-grid">
          <Field
            helpDoc="fileshare"
            label="Per Connection (Mbit/s)"
            hint={`0 for no limit · now ${mbpsText(settings.anonConnMbps)}`}
          >
            <input
              type="number"
              min={0}
              max={100000}
              value={conn}
              onChange={(e) => setConn(e.target.value)}
            />
          </Field>
          <Field
            label="Per Share (Mbit/s)"
            keepHint
            hint="All anonymous connections to one share together · 0 for no limit"
          >
            <input
              type="number"
              min={0}
              max={100000}
              value={perShare}
              onChange={(e) => setPerShare(e.target.value)}
            />
          </Field>
          <Field
            label="Anonymous Connections"
            keepHint
            hint="At most at once on this Core · 0 for no limit"
          >
            <input
              type="number"
              min={0}
              max={10000}
              value={sessions}
              onChange={(e) => setSessions(e.target.value)}
            />
          </Field>
        </div>
        <HelpTip doc="fileshare" className="muted detail">
          Shares open to the username <code>anonymous</code> on their Protocols
          tab. Anonymous access only lists and downloads.
        </HelpTip>
        {problem && changed && <p className="fs-callout">{problem}</p>}
        {changed && (
          <div>
            <Button
              busyLabel="Saving…"
              className="primary"
              disabled={busy || !!problem}
              onClick={() => save()}
            >
              Save
            </Button>
          </div>
        )}
      </div>
    </Panel>
  );
}

function PagePanel({
  page,
  onSaved,
  onDirty,
  onError,
}: {
  page: FilePage;
  onSaved: () => Promise<void>;
  onDirty: (d: boolean) => void;
  onError: (e: string) => void;
}) {
  const [title, setTitle] = useState(page.title);
  const [help, setHelp] = useState(page.helpText);
  const [host, setHost] = useState(page.hostname);
  const [sameSite, setSameSite] = useState(false);
  const [sameSiteError, setSameSiteError] = useState("");
  const [busy, setBusy] = useState(false);
  const hostChanged = host.trim() !== page.hostname;
  const changed = title !== page.title || help !== page.helpText || hostChanged;
  useEffect(() => onDirty(changed), [changed, onDirty]);
  const hostId = useId();
  const status = pageHostText(page, day);
  async function save() {
    setBusy(true);
    onError("");
    try {
      // A new hostname may ask for step-up; api() handles it.
      await api("/file-page", "PUT", {
        title,
        helpText: help,
        ...(hostChanged ? { hostname: host.trim() } : {}),
        ...(hostChanged && sameSite ? { sameSite: true } : {}),
      });
      setSameSiteError("");
      onDirty(false);
      await onSaved();
    } catch (e) {
      const m = message(e);
      if (sameSiteProblem(m)) setSameSiteError(m);
      else onError(m);
    } finally {
      setBusy(false);
    }
  }
  async function verify() {
    setBusy(true);
    onError("");
    try {
      await api("/file-page/domain/verify", "POST");
      await onSaved();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="File Share Page">
      <div className="fs-form">
        <div className="form-grid">
          <Field label="Path On Core">
            <input className="mono" value={page.path} readOnly />
          </Field>
          <div className="field">
            <label htmlFor={hostId}>Hostname</label>
            <input
              id={hostId}
              className="mono"
              value={host}
              maxLength={253}
              placeholder="None"
              spellCheck={false}
              autoCapitalize="off"
              onChange={(e) => {
                setHost(e.target.value);
                setSameSiteError("");
                setSameSite(false);
              }}
            />
            {status && !hostChanged && (
              <div className="fs-host small muted">
                <Status tone={status.tone}>{status.text}</Status>
                {page.state !== "verified" && page.record && page.token && (
                  <>
                    <span>Add a TXT record named</span>
                    <CopyRow text={page.record} />
                    <span>with the value</span>
                    <CopyRow text={page.token} />
                    <span>then point the hostname at Core.</span>
                    <span>
                      <Button
                        busyLabel="Verifying…"
                        type="button"
                        className="text-button"
                        disabled={busy}
                        onClick={() => verify()}
                      >
                        Verify
                      </Button>
                    </span>
                  </>
                )}
                {page.check?.error && <span>{page.check.error}</span>}
                {page.state === "verified" && page.certificate?.error && (
                  <span>{page.certificate.error}</span>
                )}
              </div>
            )}
          </div>
          <Field label="Title">
            <input
              maxLength={80}
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </Field>
          <Field label="Help Text">
            <input
              maxLength={500}
              value={help}
              onChange={(e) => setHelp(e.target.value)}
            />
          </Field>
        </div>
        {sameSiteError && hostChanged && (
          <>
            <p className="fs-callout">{sameSiteError}</p>
            <label className="check">
              <input
                type="checkbox"
                checked={sameSite}
                onChange={(e) => setSameSite(e.target.checked)}
              />
              <span>Same Site As Core</span>
            </label>
          </>
        )}
        {changed && (
          <div>
            <Button
              busyLabel="Saving…"
              className="primary"
              disabled={busy}
              onClick={() => save()}
            >
              Save
            </Button>
          </div>
        )}
      </div>
    </Panel>
  );
}

function ConnectorsPanel({
  list,
  onEdit,
}: {
  list: FileConnector[];
  onEdit: (c: FileConnector | "new") => void;
}) {
  return (
    <Panel
      title="SMB and NFS: LAN Connectors"
      flush
      action={
        <button className="primary" onClick={() => onEdit("new")}>
          Add Connector
        </button>
      }
    >
      <HelpTip doc="fileshare" className="panel-note">
        SMB and NFS never listen on Core. A server on the customer’s network
        presents chosen shares to that network and carries the traffic to Core
        over its own encrypted connection.
      </HelpTip>
      <p className="panel-note">
        The server’s agent must be installed with <code>--file-connector</code>;
        Core cannot turn that on.
      </p>
      <TableWrap>
        <table aria-label="LAN Connectors">
          <thead>
            <tr>
              <th>Server</th>
              <th>Protocol</th>
              <th>Listens On</th>
              <th>Clients Allowed</th>
              <th>Shares Presented</th>
              <th>State</th>
              <th aria-label="Edit" />
            </tr>
          </thead>
          <tbody>
            {list.length === 0 ? (
              <tr>
                <td colSpan={7} className="muted">
                  No connectors yet.
                </td>
              </tr>
            ) : (
              list.map((c) => {
                const state = connectorStateText(c);
                return (
                  <tr key={c.id}>
                    <th scope="row">{c.server}</th>
                    <td>{connectorProtocolLabel(c.protocol)}</td>
                    <td className="mono">{listenLabel(c.listen)}</td>
                    <td className="mono">{c.allowCidrs.join(", ")}</td>
                    <td>
                      {c.shares.map((s) => s.name).join(", ")}
                      {c.shares.length > 0 && c.identity && (
                        <>
                          {" "}
                          (read only, as{" "}
                          <span className="mono">{c.identity}</span>)
                        </>
                      )}
                      {elsewhereLines(c).map((l) => (
                        <span key={l} className="fs-sub">
                          {l}
                        </span>
                      ))}
                    </td>
                    <td>
                      <Status
                        tone={state.tone === "neutral" ? "unknown" : state.tone}
                      >
                        {state.text}
                      </Status>
                      {(state.sub || state.code) && (
                        <span className="fs-sub">
                          {state.sub}
                          {state.code && (
                            <>
                              {" "}
                              <code>{state.code}</code>
                            </>
                          )}
                        </span>
                      )}
                    </td>
                    <td>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onEdit(c)}
                      >
                        Edit
                      </button>
                    </td>
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

type AgentServer = { id: string; name: string; revoked: boolean };

function ConnectorModal({
  c,
  onClose,
  onSaved,
}: {
  c: FileConnector | null;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [servers, setServers] = useState<AgentServer[] | null>(null);
  const [server, setServer] = useState(c?.environmentId ?? "");
  const [info, setInfo] = useState<ConnectorServer | null>(null);
  const [listen, setListen] = useState<string[]>(c?.listen ?? []);
  const [cidrs, setCidrs] = useState(c?.allowCidrs.join(", ") ?? "");
  const [shares, setShares] = useState<Share[] | null>(null);
  const [chosen, setChosen] = useState<string[]>(
    c?.shares.map((s) => s.id) ?? [],
  );
  const [query, setQuery] = useState("");
  const [people, setPeople] = useState<Principal[]>([]);
  const [identity, setIdentity] = useState(c?.identityId ?? "");
  const [enabled, setEnabled] = useState(c ? c.enabled : true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const identityId = useId();
  useEffect(() => {
    api<AgentServer[]>("/agents")
      .then((l) => {
        const usable = l.filter((s) => !s.revoked);
        setServers(usable);
        setServer((v) => v || usable[0]?.id || "");
      })
      .catch((e) => setError(message(e)));
    api<Share[]>("/file-shares?state=active")
      .then(setShares)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!server) return;
    setInfo(null);
    let live = true;
    api<ConnectorServer>(
      `/file-connectors/servers/${encodeURIComponent(server)}`,
    )
      .then((i) => {
        if (live) setInfo(i);
      })
      .catch((e) => {
        if (live)
          setInfo({ protocols: [], interfaces: [], problem: message(e) });
      });
    return () => {
      live = false;
    };
  }, [server]);
  // Identity choices come from the Grant Access form's picker, which
  // answers for any share an administrator manages.
  const anyShare = shares?.[0]?.id ?? c?.shares[0]?.id ?? "";
  useEffect(() => {
    if (!anyShare) return;
    const t = setTimeout(() => {
      api<Principal[]>(
        `/file-shares/${anyShare}/principals?q=${encodeURIComponent(query)}`,
      )
        .then((l) => setPeople(l.filter((p) => p.principal === "user")))
        .catch((e) => setError(message(e)));
    }, 200);
    return () => clearTimeout(t);
  }, [anyShare, query]);
  const interfaces = info?.interfaces ?? [];
  // Listen entries the agent no longer reports stay choosable.
  const extra = listen.filter(
    (l) => !interfaces.some((i) => i.address === listenHost(l)),
  );
  function toggle(address: string, on: boolean) {
    setListen((ls) =>
      on
        ? [...ls, address]
        : ls.filter((l) => listenHost(l) !== listenHost(address)),
    );
  }
  // Presented shares that are no longer listed stay choosable, so saving
  // does not drop them unseen.
  const shareChoices: {
    id: string;
    name: string;
    server: string;
    ok: boolean;
    why: string;
  }[] = [
    ...(shares ?? []).map((s) => ({
      id: s.id,
      name: s.name,
      server: s.server ?? "",
      ok: s.protocols.includes("nfs"),
      why: "NFS Not Allowed",
    })),
    ...(c?.shares ?? [])
      .filter((s) => shares && !shares.some((x) => x.id === s.id))
      .map((s) => ({ ...s, ok: false, why: "Archived" })),
  ];
  const identities: Principal[] =
    c?.identityId && !people.some((p) => p.id === c.identityId)
      ? [
          {
            principal: "user",
            id: c.identityId,
            name: c.identity,
            detail: c.identity,
            kind: "",
          },
          ...people,
        ]
      : people;
  async function save(e: React.FormEvent) {
    e.preventDefault();
    const problem = connectorProblem({
      environmentId: server,
      listen,
      allowCidrs: cidrs,
      shares: chosen,
      identityId: identity,
      enabled,
    });
    if (problem) return setError(problem);
    setBusy(true);
    setError("");
    const input = {
      environmentId: server,
      protocol: "nfs",
      listen,
      allowCidrs: cidrList(cidrs),
      shares: chosen,
      identityId: identity,
      enabled,
      options: c?.options ?? { uid: 0, gid: 0 },
    };
    try {
      // Turning a connector on asks for step-up; api() handles it.
      if (c)
        await api(`/file-connectors/${c.id}`, "PUT", {
          ...input,
          version: c.version,
        });
      else await api("/file-connectors", "POST", input);
      await onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const option = connectorOptionText(info);
  return (
    <Modal
      title={c ? "Edit Connector" : "Add Connector"}
      onClose={() => !busy && onClose()}
      wide
    >
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Server">
            <select
              value={server}
              disabled={!!c}
              onChange={(e) => {
                setServer(e.target.value);
                setListen([]);
              }}
            >
              {!server && (
                <option value="">
                  {servers ? "Choose a server" : "Loading…"}
                </option>
              )}
              {c && !servers?.some((s) => s.id === c.environmentId) && (
                <option value={c.environmentId}>
                  {c.server} ({option})
                </option>
              )}
              {(servers ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.id === server ? `${s.name} (${option})` : s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Protocol">
            <select value="nfs" onChange={() => undefined}>
              <option value="smb" disabled>
                SMB (Not Available)
              </option>
              <option value="nfs">NFS</option>
            </select>
          </Field>
        </div>
        <fieldset>
          <legend>Listen On</legend>
          {!info && server && (
            <p className="muted detail">Asking the server’s agent…</p>
          )}
          {info && interfaces.length === 0 && extra.length === 0 && (
            <p className="muted detail">
              <AgentOptionHint
                text={info.problem || "The agent reports no addresses."}
                server={server}
                serverName={servers?.find((s) => s.id === server)?.name}
              />
            </p>
          )}
          {interfaces.map((i) => (
            <label key={i.address} className="fs-check">
              <input
                type="checkbox"
                disabled={!i.private}
                checked={
                  i.private && listen.some((l) => listenHost(l) === i.address)
                }
                onChange={(e) => toggle(i.address, e.target.checked)}
              />
              <span className="mono">
                {i.address} ({i.name})
                {!i.private && <small>Public address: never</small>}
              </span>
            </label>
          ))}
          {extra.map((l) => (
            <label key={l} className="fs-check">
              <input
                type="checkbox"
                checked
                onChange={() => toggle(l, false)}
              />
              <span className="mono">{l}</span>
            </label>
          ))}
        </fieldset>
        <Field
          label="Clients Allowed"
          keepHint
          hint="Required. Checked by the agent before any NFS traffic is read."
        >
          <input
            className="mono"
            value={cidrs}
            placeholder="10.20.0.0/22"
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => setCidrs(e.target.value)}
          />
        </Field>
        <Field label="Shares">
          <select
            multiple
            size={Math.min(6, Math.max(3, shareChoices.length))}
            value={chosen}
            onChange={(e) =>
              setChosen([...e.target.selectedOptions].map((o) => o.value))
            }
          >
            {shareChoices.map((s) => (
              <option
                key={s.id}
                value={s.id}
                disabled={!s.ok && !chosen.includes(s.id)}
              >
                {s.name} (on {s.server || "Core"}){!s.ok && ` · ${s.why}`}
              </option>
            ))}
          </select>
        </Field>
        <div className="field">
          <label htmlFor={identityId}>Identity</label>
          <input
            type="search"
            placeholder="Find a person or Share User"
            aria-label="Find an identity"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            id={identityId}
            value={identity}
            aria-describedby={identityId + "-hint"}
            onChange={(e) => setIdentity(e.target.value)}
          >
            <option value="">Choose an identity</option>
            {identities.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name === p.detail ? p.name : `${p.name} (${p.detail})`}
              </option>
            ))}
          </select>
          <HelpTip as="small" doc="fileshare" id={identityId + "-hint"}>
            Whose grants the connector uses. NFS has no per-person sign-in;
            access is always read only.
          </HelpTip>
        </div>
        <label className="fs-check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          <span>Turned On</span>
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {c ? "Save" : "Add Connector"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
