// The Protocols page of the File Sharing workspace (docs/FILE-SHARING.md):
// the protocol servers on Core and the File Share page's settings, after
// the approved mockup (docs/design/file-sharing/protocols.html). This
// version serves SFTP, SCP, WebDAV and FTPS; the LAN connectors join the
// page as they are built. The Anonymous Access panel has no mockup of
// its own: it is a small settings panel in the File Share Page panel's
// style.
import { useCallback, useEffect, useId, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, LiveNotice, SectionTitle } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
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
    ? new Date(at).toLocaleDateString(undefined, {
        day: "numeric",
        month: "short",
        year: "numeric",
      })
    : "";

export default function Protocols() {
  const [list, setList] = useState<FileProtocol[] | null>(null);
  const [page, setPage] = useState<FilePage | null>(null);
  const [settings, setSettings] = useState<FileSettings | null>(null);
  const [error, setError] = useState("");
  const [pageDirty, setDirty] = useState(false);
  const [anonDirty, setAnonDirty] = useState(false);
  const [ftpsDirty, setFtpsDirty] = useState(false);
  const dirty = pageDirty || anonDirty || ftpsDirty;
  const load = useCallback(async () => {
    try {
      const [p, pg, st] = await Promise.all([
        api<FileProtocol[]>("/file-protocols"),
        api<FilePage>("/file-page"),
        api<FileSettings>("/file-sharing/settings"),
      ]);
      setList(p);
      setPage(pg);
      setSettings(st);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    // Listener state (sessions, errors) changes without an event.
    const t = setInterval(() => {
      if (!document.hidden) void load();
    }, 15000);
    return () => clearInterval(t);
  }, [load]);
  const { stale } = useLive(
    ["api:/file-protocols", "api:/file-page", "api:/file-sharing/settings"],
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
        <p className="panel-note">Loading protocols…</p>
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
      !confirm(
        "Rotate the SSH host key? The current key keeps answering for 7 days while clients learn the new one; after that, clients that did not learn it warn about a changed key.",
      )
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
      title="SFTP And SCP"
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
          <span>{p.enabled ? "On" : "Off"}</span>
        </label>
      }
    >
      <div className="fs-protocol">
        <div className="fs-form">
          <div className="form-grid">
            <Field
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
          <label className="check">
            <input
              type="checkbox"
              checked={scp}
              onChange={(e) => setScp(e.target.checked)}
            />
            <span>
              Allow SCP
              <small>
                The legacy protocol for <code>scp -O</code>. OpenSSH 9 and later
                use SFTP for scp anyway.
              </small>
            </span>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={rsa}
              onChange={(e) => setRsa(e.target.checked)}
            />
            <span>
              Offer An RSA Host Key
              <small>For clients too old for Ed25519</small>
            </span>
          </label>
          {problem && changed && <p className="fs-callout">{problem}</p>}
          {changed && (
            <div>
              <button
                className="primary"
                disabled={busy || !!problem}
                onClick={() => void save(p.enabled)}
              >
                Save
              </button>
            </div>
          )}
        </div>
        <div className="fs-form">
          <h3>Host Key</h3>
          {!p.hostKey ? (
            <p className="muted">
              WeManageIt makes an Ed25519 host key when SFTP is first turned on.
              It is the same on every Core.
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
              <button
                disabled={busy || !!p.oldHostKey}
                onClick={() => void rotate()}
              >
                Rotate Host Key
              </button>{" "}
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
          <span>{p.enabled ? "On" : "Off"}</span>
        </label>
      }
    >
      <div className="fs-form">
        <CopyRow text={`${location.origin}/dav/`} />
        <p className="muted detail">
          Served at /dav/ on Core’s own HTTPS address, with Core’s HTTPS
          certificate. Basic authentication over TLS with file access passwords;
          no cookies.
        </p>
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
          <span>{p.enabled ? "On" : "Off"}</span>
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
              <button
                className="primary"
                disabled={busy || !!problem}
                onClick={() => void save(p.enabled)}
              >
                Save
              </button>
            </div>
          )}
        </div>
        <div className="fs-form">
          <h3>Plain FTP</h3>
          <label className="check">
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
                Recommended only for anonymous read-only shares.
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
      <div className="fs-form">
        <div className="form-grid">
          <Field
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
        <p className="muted detail">
          Shares open to the username <code>anonymous</code> on their Protocols
          tab. Anonymous access only lists and downloads.
        </p>
        {problem && changed && <p className="fs-callout">{problem}</p>}
        {changed && (
          <div>
            <button
              className="primary"
              disabled={busy || !!problem}
              onClick={() => void save()}
            >
              Save
            </button>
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
                      <button
                        type="button"
                        className="text-button"
                        disabled={busy}
                        onClick={() => void verify()}
                      >
                        Verify
                      </button>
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
            <button
              className="primary"
              disabled={busy}
              onClick={() => void save()}
            >
              Save
            </button>
          </div>
        )}
      </div>
    </Panel>
  );
}
