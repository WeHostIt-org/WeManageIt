// The Protocols page of the File Sharing workspace (docs/FILE-SHARING.md):
// the protocol servers on Core and the File Share page's settings, after
// the approved mockup (docs/design/file-sharing/protocols.html). This
// version serves SFTP and SCP; WebDAV, FTPS and the LAN connectors join
// the page as they are built.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, LiveNotice, SectionTitle } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  listenProblem,
  listenerText,
  type FilePage,
  type FileProtocol,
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
  const [error, setError] = useState("");
  const [dirty, setDirty] = useState(false);
  const load = useCallback(async () => {
    try {
      const [p, pg] = await Promise.all([
        api<FileProtocol[]>("/file-protocols"),
        api<FilePage>("/file-page"),
      ]);
      setList(p);
      setPage(pg);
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
  const { stale } = useLive(["api:/file-protocols", "api:/file-page"], load, {
    dirty: () => dirty,
  });
  const sftp = list?.find((p) => p.protocol === "sftp");
  const standby = sftp?.state.role === "standby";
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
          Core with the client’s address. Sessions are counted there.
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
          <PagePanel
            key={page.title + page.helpText}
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
  const [busy, setBusy] = useState(false);
  const changed = title !== page.title || help !== page.helpText;
  useEffect(() => onDirty(changed), [changed, onDirty]);
  async function save() {
    setBusy(true);
    onError("");
    try {
      await api("/file-page", "PUT", { title, helpText: help });
      onDirty(false);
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
          <Field
            label="Hostname"
            hint="A hostname of its own comes in a later update"
          >
            <input
              className="mono"
              value={page.hostname}
              readOnly
              placeholder="None"
            />
          </Field>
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
