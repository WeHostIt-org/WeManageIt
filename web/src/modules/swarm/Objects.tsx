import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Plus, RefreshCw, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { Confirm, type Access } from "./Services";
import type { FileReference } from "./serviceTypes";
import { lines, pairs } from "./types";

export type ObjectKind = "configs" | "secrets";

type SwarmObject = {
  id: string;
  name: string;
  labels: Record<string, string>;
  templating?: string;
  driver?: string;
  stack?: string;
  base: string;
  usedBy: string[];
  data?: string;
  binary?: boolean;
  version: number;
  createdAt: string;
  updatedAt: string;
};

type Rotation = {
  id: string;
  name: string;
  updated: string[];
  failed: Record<string, string>;
  removed: boolean;
  retained?: string;
};

const word = (kind: ObjectKind) => (kind === "configs" ? "config" : "secret");

// ObjectsTab lists configs or secrets, versions of one together.
export function ObjectsTab({
  swarm,
  kind,
  access,
}: {
  swarm: string;
  kind: ObjectKind;
  access: Access;
}) {
  const [items, setItems] = useState<SwarmObject[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [filter, setFilter] = useState(""),
    [creating, setCreating] = useState(false),
    [open, setOpen] = useState<SwarmObject | null>(null),
    [rotating, setRotating] = useState<SwarmObject | null>(null),
    [removing, setRemoving] = useState<SwarmObject | null>(null);
  const base = `/swarms/${swarm}/${kind}`;
  async function load() {
    try {
      setItems(await api<SwarmObject[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [base]);
  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase();
    return (items ?? []).filter(
      (o) =>
        !q ||
        o.name.toLowerCase().includes(q) ||
        o.usedBy.some((s) => s.toLowerCase().includes(q)) ||
        Object.entries(o.labels).some(([k, v]) =>
          `${k}=${v}`.toLowerCase().includes(q),
        ),
    );
  }, [items, filter]);
  // The list is sorted newest first within each base name.
  const latest = new Set<string>(),
    bases = new Set<string>();
  for (const o of items ?? [])
    if (!bases.has(o.base)) {
      bases.add(o.base);
      latest.add(o.name);
    }
  return (
    <>
      <div className="swarm-toolbar">
        <input
          type="search"
          aria-label={`Filter ${kind}`}
          placeholder="Filter by name, label or service"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <span className="spacer" />
        <button type="button" onClick={() => void load()}>
          <RefreshCw size={17} aria-hidden="true" />
          Refresh
        </button>
        {access.admin && (
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={17} aria-hidden="true" />
            Create {word(kind)}
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <Panel
        title={kind === "configs" ? "Configs" : "Secrets"}
        flush
        meta={
          kind === "secrets"
            ? "Secret content is never shown"
            : items
              ? `${items.length} total`
              : undefined
        }
      >
        {!items && !error && <p className="panel-note">Reading {kind}…</p>}
        {items?.length === 0 && (
          <p className="panel-note">
            {kind === "configs"
              ? "No configs. Configs hold files services read, such as an application's settings."
              : "No secrets. Secrets hold passwords, keys and certificates; services read them from /run/secrets."}
          </p>
        )}
        {items && items.length > 0 && (
          <div className="table-scroll" tabIndex={0} aria-label={kind}>
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Used by</th>
                  <th scope="col">Labels</th>
                  <th scope="col">Created</th>
                  {access.admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {shown.map((o) => (
                  <tr key={o.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => setOpen(o)}
                      >
                        {o.name}
                      </button>
                      <small className="row-detail">
                        {[
                          o.name !== o.base && `version of ${o.base}`,
                          !latest.has(o.name) && "older version",
                          o.templating && `template: ${o.templating}`,
                          o.driver && `driver: ${o.driver}`,
                          o.stack && `stack ${o.stack}`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    </th>
                    <td>
                      {o.usedBy.length ? (
                        o.usedBy.join(", ")
                      ) : (
                        <Status tone="neutral">Unused</Status>
                      )}
                    </td>
                    <td className="mono-cell">
                      {Object.entries(o.labels)
                        .filter(
                          ([k]) =>
                            k !== "com.docker.stack.namespace" &&
                            k !== "io.wemanageit.rotation.base",
                        )
                        .map(([k, v]) => `${k}=${v}`)
                        .join(" ") || "—"}
                    </td>
                    <td>
                      <Ago at={o.createdAt} />
                    </td>
                    {access.admin && (
                      <td>
                        <div className="swarm-row-actions">
                          {!o.driver && (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setRotating(o)}
                              aria-label={`Rotate ${o.name}`}
                            >
                              Rotate
                            </button>
                          )}
                          <button
                            type="button"
                            className="text-button"
                            disabled={o.usedBy.length > 0}
                            title={
                              o.usedBy.length
                                ? "In use; rotate it or change the services first"
                                : undefined
                            }
                            onClick={() => setRemoving(o)}
                            aria-label={`Remove ${o.name}`}
                          >
                            Remove
                          </button>
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {creating && (
        <CreateObject
          base={base}
          kind={kind}
          onClose={() => setCreating(false)}
          onDone={(name) => {
            setCreating(false);
            setNotice(`Created ${name}.`);
            void load();
          }}
        />
      )}
      {open && (
        <ObjectDetail
          base={base}
          kind={kind}
          item={open}
          admin={access.admin}
          onClose={() => setOpen(null)}
          onChanged={() => {
            setOpen(null);
            void load();
          }}
        />
      )}
      {rotating && (
        <RotateObject
          base={base}
          kind={kind}
          item={rotating}
          onClose={() => setRotating(null)}
          onDone={(r) => {
            setRotating(null);
            const failed = Object.entries(r.failed);
            setNotice(
              `Created ${r.name}` +
                (r.updated.length
                  ? ` and moved ${r.updated.join(", ")} onto it; Docker rolls the services out with their update policy.`
                  : "; no service used the old version.") +
                (failed.length
                  ? ` Docker refused to update ${failed.map(([s, e]) => `${s} (${e})`).join(", ")}.`
                  : "") +
                (r.removed ? ` Removed ${rotating.name}.` : "") +
                (r.retained ? ` ${r.retained}.` : ""),
            );
            void load();
          }}
        />
      )}
      {removing && (
        <Confirm
          title={`Remove ${removing.name}`}
          text={`Removes this ${word(kind)} from the Swarm. Services that are not using it are unaffected. This cannot be undone.`}
          action={`Remove ${word(kind)}`}
          danger
          run={() =>
            api(`${base}/${encodeURIComponent(removing.name)}`, "DELETE")
          }
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            void load();
          }}
        />
      )}
    </>
  );
}

function CreateObject({
  base,
  kind,
  onClose,
  onDone,
}: {
  base: string;
  kind: ObjectKind;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const [name, setName] = useState(""),
    [data, setData] = useState(""),
    [labels, setLabels] = useState(""),
    [templating, setTemplating] = useState(false),
    [external, setExternal] = useState(false),
    [driver, setDriver] = useState(""),
    [options, setOptions] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base, "POST", {
        name,
        data: external ? "" : data,
        labels: pairs("labels", labels),
        templating: templating ? "golang" : "",
        driver: external ? driver : "",
        driverOptions: external ? pairs("driver options", options) : {},
      });
      onDone(name);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Create ${word(kind)}`} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field
          label="Name"
          hint="Letters, digits, ., _ and -. Rotating it later creates name.v2, name.v3…"
        >
          <input
            required
            maxLength={64}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {kind === "secrets" && (
          <label className="check">
            <input
              type="checkbox"
              checked={external}
              onChange={(e) => setExternal(e.target.checked)}
            />
            Keep the content in an external secret store (a driver plugin)
          </label>
        )}
        {external ? (
          <div className="form-grid">
            <Field label="Driver plugin" hint="Such as vault-secrets:latest.">
              <input
                required
                value={driver}
                onChange={(e) => setDriver(e.target.value)}
              />
            </Field>
            <Field label="Driver options" hint="key=value, one per line.">
              <textarea
                className="mono"
                rows={3}
                value={options}
                onChange={(e) => setOptions(e.target.value)}
              />
            </Field>
          </div>
        ) : (
          <Field
            label="Content"
            hint={
              kind === "secrets"
                ? "Stored encrypted in the Swarm's Raft log and never shown again, here or by Docker."
                : "Up to 500 KiB of text."
            }
          >
            <textarea
              className="mono"
              rows={kind === "secrets" ? 4 : 10}
              spellCheck={false}
              required
              value={data}
              onChange={(e) => setData(e.target.value)}
            />
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={templating}
            onChange={(e) => setTemplating(e.target.checked)}
          />
          Render as a Go template for each task (template driver golang), with
          values such as {"{{ .Service.Name }}"} and {'{{ env "PORT" }}'}
        </label>
        <Field label="Labels" hint="key=value, one per line.">
          <textarea
            className="mono"
            rows={3}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create {word(kind)}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ObjectDetail({
  base,
  kind,
  item,
  admin,
  onClose,
  onChanged,
}: {
  base: string;
  kind: ObjectKind;
  item: SwarmObject;
  admin: boolean;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [full, setFull] = useState<SwarmObject | null>(null),
    [labels, setLabels] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const path = `${base}/${encodeURIComponent(item.name)}`;
  useEffect(() => {
    api<SwarmObject>(path)
      .then((o) => {
        setFull(o);
        setLabels(
          lines(
            Object.fromEntries(
              Object.entries(o.labels).filter(
                ([k]) =>
                  k !== "com.docker.stack.namespace" &&
                  k !== "io.wemanageit.rotation.base",
              ),
            ),
          ),
        );
      })
      .catch((e) => setError(message(e)));
  }, [path]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(path, "PUT", {
        labels: pairs("labels", labels),
        version: full?.version,
      });
      onChanged();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={item.name} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Facts
          items={[
            ["Used by", item.usedBy.join(", ") || "No service"],
            ["Versions share", item.base],
            ["Template driver", item.templating || "None"],
            ...(item.driver
              ? ([["External driver", item.driver]] as [string, string][])
              : []),
            ["Stack", item.stack || "—"],
            ["ID", item.id],
          ]}
        />
        {kind === "configs" && full && (
          <Field
            label="Content"
            hint="Configs cannot change; rotate to replace."
          >
            <textarea
              className="mono"
              readOnly
              rows={10}
              value={
                full.binary ? "Binary content is not shown." : (full.data ?? "")
              }
            />
          </Field>
        )}
        {kind === "secrets" && (
          <p className="panel-text">
            Secret content is never shown. Services read it from{" "}
            <code>/run/secrets</code>; rotate it to replace it.
          </p>
        )}
        <Field
          label="Labels"
          hint={
            admin
              ? "key=value, one per line. Labels are the only thing a Swarm lets change."
              : undefined
          }
        >
          <textarea
            className="mono"
            rows={3}
            readOnly={!admin}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          {admin && (
            <button className="primary" disabled={busy || !full}>
              Save Labels
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}

function RotateObject({
  base,
  kind,
  item,
  onClose,
  onDone,
}: {
  base: string;
  kind: ObjectKind;
  item: SwarmObject;
  onClose: () => void;
  onDone: (r: Rotation) => void;
}) {
  const [data, setData] = useState(""),
    [removeOld, setRemoveOld] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function rotate(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<Rotation>(
          `${base}/${encodeURIComponent(item.name)}/rotate`,
          "POST",
          { data, removeOld },
        ),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Rotate ${item.name}`} onClose={onClose} wide>
      <form onSubmit={rotate}>
        <ErrorBox error={error} />
        <p>
          Swarm {kind} cannot change, so rotating creates the next version of{" "}
          <strong>{item.base}</strong> with the new content and moves{" "}
          {item.usedBy.length
            ? `${item.usedBy.join(", ")} onto it. Each service rolls out with its update policy.`
            : "the services that use it onto it. No service uses this version now."}
        </p>
        <Field label="New content">
          <textarea
            className="mono"
            rows={kind === "secrets" ? 4 : 10}
            spellCheck={false}
            required
            value={data}
            onChange={(e) => setData(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={removeOld}
            onChange={(e) => setRemoveOld(e.target.checked)}
          />
          Remove {item.name} once every service has moved (rolling a service
          back to it is then no longer possible)
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Rotate
          </button>
        </div>
      </form>
    </Modal>
  );
}

// FileReferences edits a service's configs or secrets.
export function FileReferences({
  kind,
  value,
  options,
  onChange,
}: {
  kind: ObjectKind;
  value: FileReference[];
  options: string[];
  onChange: (refs: FileReference[]) => void;
}) {
  const set = (i: number, patch: Partial<FileReference>) =>
    onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  return (
    <>
      <div className="swarm-rows">
        {value.map((r, i) => (
          <div key={i}>
            <Field label={kind === "configs" ? "Config" : "Secret"}>
              <input
                required
                list={`swarm-${kind}-names`}
                value={r.name}
                onChange={(e) => set(i, { name: e.target.value })}
              />
            </Field>
            <Field label="File in the container">
              <input
                className="mono"
                placeholder={
                  kind === "configs"
                    ? `/${r.name || "name"}`
                    : `/run/secrets/${r.name || "name"}`
                }
                value={r.target ?? ""}
                onChange={(e) => set(i, { target: e.target.value })}
              />
            </Field>
            <Field label="Mode">
              <input
                className="mono"
                placeholder="0444"
                value={r.mode ?? ""}
                onChange={(e) => set(i, { mode: e.target.value })}
              />
            </Field>
            <Field label="Owner">
              <input
                className="mono"
                placeholder="0:0"
                value={r.uid || r.gid ? `${r.uid ?? "0"}:${r.gid ?? "0"}` : ""}
                onChange={(e) => {
                  const [uid, gid] = e.target.value.split(":");
                  set(i, { uid: uid || undefined, gid: gid || undefined });
                }}
              />
            </Field>
            <button
              type="button"
              className="icon-button"
              aria-label={`Remove ${word(kind)} ${r.name || i + 1}`}
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <X size={17} />
            </button>
          </div>
        ))}
      </div>
      <datalist id={`swarm-${kind}-names`}>
        {options.map((o) => (
          <option key={o} value={o} />
        ))}
      </datalist>
      <button
        type="button"
        className="text-button"
        onClick={() => onChange([...value, { name: "" }])}
      >
        <Plus size={16} aria-hidden="true" /> Attach {word(kind)}
      </button>
    </>
  );
}

// useObjectNames lists config or secret names for the editor's choices.
export function useObjectNames(swarm: string, kind: ObjectKind) {
  const [names, setNames] = useState<string[]>([]);
  useEffect(() => {
    api<SwarmObject[]>(`/swarms/${swarm}/${kind}`)
      .then((list) => setNames(list.map((o) => o.name)))
      .catch(() => setNames([]));
  }, [swarm, kind]);
  return names;
}
