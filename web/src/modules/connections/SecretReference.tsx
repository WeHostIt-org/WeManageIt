// SecretReference chooses a bao://<mount>/<path>#<key> reference in the
// default OpenBao or Vault backend: browse folders and secrets, pick a key,
// test that it resolves, or write a New Secret first. Values never come to
// the browser: browsing answers with names, a test with OK, version and
// time only, and New Secret sends values one way.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  ChevronRight,
  FileKey,
  Folder,
  KeyRound,
  Plus,
  Trash2,
  Vault,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import {
  isBrowsable,
  isReference,
  parseReference as parse,
} from "./references";
import "./connections.css";

export { isReference };

type Backend = {
  available: boolean;
  message?: string;
  name?: string;
  kind?: string;
  managed: boolean;
  prefix?: string;
};
type Folder = { path: string; folders: string[]; secrets: string[] };
type Keys = { path: string; keys: string[]; version: number };
type Test = {
  ok: boolean;
  message: string;
  version?: number;
  updatedAt?: string;
  milliseconds: number;
};

const query = (o: Record<string, string | undefined>) =>
  "?" +
  Object.entries(o)
    .filter(([, v]) => v)
    .map(([k, v]) => k + "=" + encodeURIComponent(v!))
    .join("&");

const parent = (path: string) => path.split("/").slice(0, -1).join("/");

// TestReference resolves a reference in Core and reports only whether it
// worked.
export function TestReference({
  reference,
  workspaceId,
}: {
  reference: string;
  workspaceId?: string;
}) {
  const [result, setResult] = useState<Test | "testing" | null>(null);
  useEffect(() => setResult(null), [reference]);
  return (
    <span className="sr-test" aria-live="polite">
      <button
        type="button"
        disabled={!isReference(reference) || result === "testing"}
        onClick={() => {
          setResult("testing");
          api<Test>("/secret-references/test", "POST", {
            reference,
            workspaceId: workspaceId ?? "",
          })
            .then(setResult)
            .catch((e) =>
              setResult({ ok: false, message: message(e), milliseconds: 0 }),
            );
        }}
      >
        {result === "testing" ? "Testing…" : "Test Reference"}
      </button>
      {result && result !== "testing" && (
        <Status tone={result.ok ? "good" : "bad"}>
          {result.ok
            ? `Resolves · version ${result.version ?? "?"} · ${result.milliseconds} ms`
            : result.message}
        </Status>
      )}
    </span>
  );
}

function NewSecret({
  folder,
  workspaceId,
  onCreated,
  onCancel,
}: {
  folder: string;
  workspaceId?: string;
  onCreated: (reference: string) => void;
  onCancel: () => void;
}) {
  const [path, setPath] = useState(folder ? folder + "/" : "secret/"),
    [rows, setRows] = useState([{ key: "value", value: "" }]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api<{ reference: string }>("/secret-references", "POST", {
        path: path.trim().replace(/\/+$/, ""),
        data: Object.fromEntries(rows.map((r) => [r.key.trim(), r.value])),
        workspaceId: workspaceId ?? "",
      });
      // The reference names the first key; keep the one the user put first.
      onCreated(parse(r.reference).path + "#" + rows[0].key.trim());
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="sr-new" onSubmit={create}>
      <h3>New Secret</h3>
      <p className="muted small">
        Writes a new secret to OpenBao. It never replaces one that exists, and
        the values are not shown again here.
      </p>
      <ErrorBox error={error} />
      <Field label="Path" hint="<mount>/<path>, such as secret/web/db">
        <input
          required
          value={path}
          spellCheck={false}
          onChange={(e) => setPath(e.target.value)}
        />
      </Field>
      {rows.map((r, i) => (
        <div className="sr-new-row" key={i}>
          <input
            aria-label={`Key ${i + 1}`}
            required
            pattern="[A-Za-z0-9_.\-]+"
            placeholder="Key"
            value={r.key}
            onChange={(e) =>
              setRows(
                rows.map((x, j) =>
                  j === i ? { ...x, key: e.target.value } : x,
                ),
              )
            }
          />
          <input
            aria-label={`Value ${i + 1}`}
            type="password"
            autoComplete="new-password"
            required
            placeholder="Value"
            value={r.value}
            onChange={(e) =>
              setRows(
                rows.map((x, j) =>
                  j === i ? { ...x, value: e.target.value } : x,
                ),
              )
            }
          />
          {rows.length > 1 && (
            <button
              type="button"
              className="icon-button"
              aria-label={`Remove key ${i + 1}`}
              onClick={() => setRows(rows.filter((_, j) => j !== i))}
            >
              <Trash2 size={16} />
            </button>
          )}
        </div>
      ))}
      <div className="form-actions">
        <button
          type="button"
          disabled={rows.length >= 32}
          onClick={() => setRows([...rows, { key: "", value: "" }])}
        >
          <Plus size={16} /> Add Key
        </button>
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <button className="primary" disabled={busy}>
          {busy ? "Creating…" : "Create Secret"}
        </button>
      </div>
    </form>
  );
}

// ReferencePicker is the dialog: it calls onPick with the chosen
// reference.
export function ReferencePicker({
  value,
  workspaceId,
  onPick,
  onClose,
}: {
  value?: string;
  workspaceId?: string;
  onPick: (reference: string) => void;
  onClose: () => void;
}) {
  const start = isBrowsable(value) ? parse(value) : null;
  const [backend, setBackend] = useState<Backend | null>(null),
    [folder, setFolder] = useState<Folder | null>(null),
    [location, setLocation] = useState(start ? parent(start.path) : ""),
    [secret, setSecret] = useState(start?.path ?? ""),
    [keys, setKeys] = useState<Keys | null>(null),
    [key, setKey] = useState(start?.key ?? "value"),
    [typed, setTyped] = useState(isReference(value) ? value.trim() : ""),
    [creating, setCreating] = useState(false),
    [error, setError] = useState("");
  const reference = typed || (secret ? `bao://${secret}#${key}` : "");

  const loadBackend = useCallback(
    () =>
      api<Backend>("/secret-references/backend" + query({ workspaceId }))
        .then(setBackend)
        .catch((e) =>
          setBackend({ available: false, managed: false, message: message(e) }),
        ),
    [workspaceId],
  );
  const browse = useCallback(
    (path: string) =>
      api<Folder>("/secret-references/browse" + query({ path, workspaceId }))
        .then((f) => {
          setFolder(f);
          setLocation(f.path);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [workspaceId],
  );
  useEffect(() => {
    void loadBackend();
  }, [loadBackend]);
  useEffect(() => {
    if (backend?.available) void browse(location);
    // Browse once the backend is known; later moves call browse directly.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend?.available, browse]);
  // The add-on sealing or a backend changing shows here as it happens.
  useLive(["api:/secret-backends", "api:/addons/openbao"], () => {
    void loadBackend();
    if (backend?.available) void browse(location);
  });

  function open(path: string) {
    setSecret(path);
    setTyped("");
    setKeys(null);
    api<Keys>("/secret-references/keys" + query({ path, workspaceId }))
      .then((k) => {
        setKeys(k);
        setKey(k.keys.includes(key) ? key : (k.keys[0] ?? "value"));
        setError("");
      })
      .catch((e) => setError(message(e)));
  }
  useEffect(() => {
    if (start && backend?.available) open(start.path);
    // Only for the reference the dialog opened with.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend?.available]);

  const crumbs = (folder?.path ?? location).split("/").filter(Boolean);
  return (
    <Modal title="Choose an OpenBao Secret" onClose={onClose} wide>
      <div className="sr-picker">
        {!backend ? (
          <p className="muted">Looking for the default backend…</p>
        ) : !backend.available ? (
          <div className="notice">
            <p>
              {backend.message ||
                "There is no default OpenBao or Vault backend."}{" "}
              An administrator sets one in Integrations › Shared configuration ›
              Secret Backends, or installs the OpenBao add-on.
            </p>
          </div>
        ) : (
          <p className="muted small sr-backend">
            <Vault size={14} aria-hidden="true" /> Reads from{" "}
            <strong>{backend.name}</strong>
            {backend.managed ? " (the OpenBao add-on)" : ""}
            {backend.prefix
              ? `; this workspace may use secrets under ${backend.prefix}/`
              : ""}
          </p>
        )}
        <ErrorBox error={error} />
        {backend?.available && !creating && (
          <div className="sr-browser">
            <nav className="sr-crumbs" aria-label="Folder">
              {crumbs.map((c, i) => (
                <span key={i}>
                  {i > 0 && <ChevronRight size={14} aria-hidden="true" />}
                  <button
                    type="button"
                    className="text-button"
                    onClick={() =>
                      void browse(crumbs.slice(0, i + 1).join("/"))
                    }
                  >
                    {c}
                  </button>
                </span>
              ))}
            </nav>
            <ul className="sr-list" aria-label="Folders and secrets">
              {folder?.folders.map((f) => (
                <li key={"f" + f}>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => void browse(folder.path + "/" + f)}
                  >
                    <Folder size={16} aria-hidden="true" /> {f}/
                  </button>
                </li>
              ))}
              {folder?.secrets.map((s) => {
                const path = folder.path + "/" + s;
                return (
                  <li key={"s" + s}>
                    <button
                      type="button"
                      className="text-button"
                      aria-pressed={secret === path && !typed}
                      onClick={() => open(path)}
                    >
                      <FileKey size={16} aria-hidden="true" /> {s}
                    </button>
                  </li>
                );
              })}
              {folder &&
                folder.folders.length + folder.secrets.length === 0 && (
                  <li className="muted">This folder is empty.</li>
                )}
            </ul>
            {keys && secret && !typed && (
              <Field
                helpDoc="connections"
                label="Key"
                hint={`Version ${keys.version} of ${keys.path}`}
              >
                <select value={key} onChange={(e) => setKey(e.target.value)}>
                  {keys.keys.map((k) => (
                    <option key={k}>{k}</option>
                  ))}
                </select>
              </Field>
            )}
          </div>
        )}
        {creating ? (
          <NewSecret
            folder={folder?.path ?? location}
            workspaceId={workspaceId}
            onCancel={() => setCreating(false)}
            onCreated={(ref) => {
              setCreating(false);
              const p = parse(ref);
              setKey(p.key);
              void browse(parent(p.path));
              open(p.path);
            }}
          />
        ) : (
          <>
            <Field
              label="Reference"
              hint="Or type a reference: bao://<mount>/<path>#<key>, azurekv://<backend>/<name> or awssm://<backend>/<name>#<field>"
            >
              <input
                spellCheck={false}
                value={reference}
                placeholder="bao://secret/web/db#password"
                onChange={(e) => setTyped(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <TestReference reference={reference} workspaceId={workspaceId} />
              {backend?.available && (
                <button type="button" onClick={() => setCreating(true)}>
                  <KeyRound size={16} /> New Secret
                </button>
              )}
              <button type="button" onClick={onClose}>
                Cancel
              </button>
              <button
                type="button"
                className="primary"
                disabled={!isReference(reference)}
                onClick={() => onPick(reference.trim())}
              >
                Use Reference
              </button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}

// ReferenceButton opens the picker beside a field.
export function ReferenceButton({
  value,
  workspaceId,
  onPick,
  label = "Choose OpenBao Secret",
}: {
  value?: string;
  workspaceId?: string;
  onPick: (reference: string) => void;
  label?: string;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        <Vault size={16} aria-hidden="true" /> {label}
      </button>
      {open && (
        <ReferencePicker
          value={value}
          workspaceId={workspaceId}
          onClose={() => setOpen(false)}
          onPick={(r) => {
            setOpen(false);
            onPick(r);
          }}
        />
      )}
    </>
  );
}
