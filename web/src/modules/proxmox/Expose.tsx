// Expose through the proxy (docs/PROXMOX.md#expose): publish an app of a
// guest through a connected reverse proxy plugin, or record that it stays
// internal. Used on each guest and as a step of the create wizard. Core
// checks every value and every right again; nothing is public by default.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import {
  exposeProblem,
  exposureState,
  internalOnly,
  mayChange,
  mayRemove,
  type ExposeInput,
} from "./exposemodel";

export { exposeProblem, internalOnly, type ExposeInput };

export type Exposure = Omit<ExposeInput, "mode"> & {
  id: string;
  vmid: number;
  guest: string;
  mode: string;
  state: string;
  detail: string;
  resourceId: string;
  tunnel: string;
  tunnelNote: string;
  intent: string;
  addresses: string[];
  expiresAt: string | null;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
};

type Choice = { id: string; label: string };
type Publisher = {
  plugin: string;
  name: string;
  label: string;
  right: string;
  connections: { id: string; name: string }[];
};
type Options = {
  authProviders: Choice[];
  groups: Choice[];
  targetModes: Choice[];
  note: string;
};

export const modeLabels: Record<string, string> = {
  internal: "Internal Only",
  private: "Private, Sign-In Required",
  public: "Public, No Sign-In",
};

const tunnelLabels: Record<string, [string, "good" | "warn" | "unknown"]> = {
  "picked-up": ["Tunnel picked it up", "good"],
  pending: ["Tunnel not updated yet", "warn"],
  recreate: ["Tunnel needs recreating", "warn"],
  unknown: ["Tunnel state unknown", "unknown"],
};

/** ExposeFields asks how an app is reached; the proxy's own choices come
 * from its plugin. */
export function ExposeFields({
  value,
  onChange,
}: {
  value: ExposeInput;
  onChange: (v: ExposeInput) => void;
}) {
  const [publishers, setPublishers] = useState<Publisher[] | null>(null),
    [options, setOptions] = useState<Options | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Publisher[]>("/proxmox-expose/publishers")
      .then(setPublishers)
      .catch((e: unknown) => {
        setPublishers([]);
        setError(message(e));
      });
  }, []);
  useEffect(() => {
    setOptions(null);
    if (!value.plugin) return;
    const q = new URLSearchParams({
      plugin: value.plugin,
      connection: value.connection,
    });
    api<Options>("/proxmox-expose/options?" + q)
      .then(setOptions)
      .catch((e: unknown) => setError(message(e)));
  }, [value.plugin, value.connection]);
  const set = (p: Partial<ExposeInput>) => onChange({ ...value, ...p });
  const proxies = (publishers ?? []).flatMap((p) =>
    p.connections.map((c) => ({
      key: p.plugin + "|" + c.id,
      label: c.name && c.name !== p.name ? `${p.label} (${c.name})` : p.label,
      plugin: p.plugin,
      connection: c.id,
    })),
  );
  return (
    <>
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field
          helpDoc="proxmox.expose"
          label="Exposure"
          hint="A guest with no exposure is recorded as internal only."
        >
          <select
            value={value.mode}
            onChange={(e) =>
              set({ mode: e.target.value as ExposeInput["mode"] })
            }
          >
            {Object.entries(modeLabels).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        {value.mode !== "internal" && (
          <>
            <Field label="Proxy" required>
              <select
                value={
                  value.plugin ? value.plugin + "|" + value.connection : ""
                }
                onChange={(e) => {
                  const p = proxies.find((x) => x.key === e.target.value);
                  set({
                    plugin: p?.plugin ?? "",
                    connection: p?.connection ?? "",
                    authProvider: "",
                    groups: [],
                    targetMode: "",
                  });
                }}
              >
                <option value="">
                  {proxies.length ? "Choose…" : "No proxy plugin connected"}
                </option>
                {proxies.map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Hostname" required>
              <input
                value={value.hostname}
                placeholder="app.example.com"
                onChange={(e) => set({ hostname: e.target.value.trim() })}
              />
            </Field>
            <Field label="Guest Port" required>
              <input
                type="number"
                min={1}
                max={65535}
                value={value.port || ""}
                onChange={(e) => set({ port: Number(e.target.value) })}
              />
            </Field>
            {(options?.targetModes.length ?? 0) > 0 && (
              <Field
                label="Target"
                hint="How the proxy reaches the guest, as the proxy offers."
              >
                <select
                  value={value.targetMode}
                  onChange={(e) => set({ targetMode: e.target.value })}
                >
                  <option value="">The Proxy's Default</option>
                  {options?.targetModes.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.label}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {value.mode === "private" && (
              <Field label="Sign-In" required>
                <select
                  value={value.authProvider}
                  onChange={(e) => set({ authProvider: e.target.value })}
                >
                  <option value="">Choose…</option>
                  {options?.authProviders.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.label}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <Field
              label="Reason"
              required={value.mode === "public"}
              hint={
                value.mode === "public"
                  ? "Why this app is open to anyone. Recorded with the intent."
                  : "Recorded with the intent."
              }
            >
              <input
                value={value.note}
                maxLength={200}
                onChange={(e) => set({ note: e.target.value })}
              />
            </Field>
          </>
        )}
      </div>
      {value.mode === "private" && (options?.groups.length ?? 0) > 0 && (
        <fieldset>
          <legend>Allowed Roles or Groups</legend>
          {options?.groups.map((g) => (
            <label key={g.id} className="check">
              <input
                type="checkbox"
                checked={value.groups.includes(g.id)}
                onChange={(e) =>
                  set({
                    groups: e.target.checked
                      ? [...value.groups, g.id]
                      : value.groups.filter((x) => x !== g.id),
                  })
                }
              />{" "}
              {g.label}
            </label>
          ))}
        </fieldset>
      )}
      {value.mode === "private" && value.groups.length === 0 && (
        <label className="check">
          <input
            type="checkbox"
            checked={!!value.confirmNoGroups}
            onChange={(e) => set({ confirmNoGroups: e.target.checked })}
          />{" "}
          Let Everyone Who Can Use This Sign-In In
        </label>
      )}
      {value.mode !== "internal" && (
        <p className="panel-note">
          Publishing needs a recent sign-in. The proxy reaches the guest at the
          addresses its guest agent or cards report.
        </p>
      )}
      {options?.note && <p className="panel-note">{options.note}</p>}
    </>
  );
}

/** GuestExpose lists a guest's exposures and publishes new ones. */
export function GuestExpose({
  cluster,
  vmid,
  guestName,
}: {
  cluster: string;
  vmid: number;
  guestName: string;
}) {
  const path = `/proxmox/${cluster}/guests/${vmid}/expose`;
  const [list, setList] = useState<Exposure[] | null>(null),
    [error, setError] = useState(""),
    [adding, setAdding] = useState(false),
    [changing, setChanging] = useState<Exposure | null>(null),
    [removing, setRemoving] = useState<Exposure | null>(null);
  const load = useCallback(() => {
    api<Exposure[]>(path)
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e: unknown) => setError(message(e)));
  }, [path]);
  useEffect(load, [load]);
  const check = (e: Exposure) =>
    void api(`${path}/${e.id}/check`, "POST")
      .then(load)
      .catch((x: unknown) => setError(message(x)));
  return (
    <Panel
      title="Exposure"
      flush
      action={
        <button type="button" onClick={() => setAdding(true)}>
          Expose…
        </button>
      }
    >
      <ErrorBox error={error} />
      {list && list.length === 0 ? (
        <Empty title="Internal Only">
          Nothing of {guestName} is published through a proxy.
        </Empty>
      ) : (
        <TableWrap label={`Exposures of ${guestName}`}>
          <table>
            <thead>
              <tr>
                <th>App</th>
                <th>Exposure</th>
                <th>Result</th>
                <th>Network Paths</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(list ?? []).map((e) => {
                const [tunnel, tone] =
                  tunnelLabels[e.tunnel] ?? tunnelLabels.unknown;
                return (
                  <tr key={e.id}>
                    <td>
                      {e.mode === "internal"
                        ? "Whole guest"
                        : `${e.hostname} to port ${e.port}`}
                      <p className="panel-note">
                        {e.createdBy}, {formatDateTime(e.createdAt)}
                      </p>
                    </td>
                    <td className="expose-mode">
                      <Badge tone={e.mode === "public" ? "warn" : "neutral"}>
                        {modeLabels[e.mode] ?? e.mode}
                      </Badge>
                      {e.authProvider && <p>Sign-in: {e.authProvider}</p>}
                      {e.groups.length > 0 && (
                        <p>Allowed: {e.groups.join(", ")}</p>
                      )}
                    </td>
                    <td>
                      <Status tone={exposureState(e.state)[1]}>
                        {exposureState(e.state)[0]}
                      </Status>
                      <p>{e.detail}</p>
                      {e.state === "waiting" && e.expiresAt && (
                        <p className="panel-note">
                          Expires {formatDateTime(e.expiresAt)}
                        </p>
                      )}
                      {e.mode !== "internal" && e.state === "done" && (
                        <p>
                          <Status tone={tone}>{tunnel}</Status> {e.tunnelNote}
                        </p>
                      )}
                    </td>
                    <td>
                      {e.intent === "recorded"
                        ? "Intent recorded"
                        : e.intent === "not-a-server"
                          ? "Not recorded: the guest never became a Server"
                          : e.intent === "refused"
                            ? "Not recorded: the guest changed, or the person who asked may no longer declare it"
                            : e.intent === "withdrawn"
                              ? "Intent withdrawn"
                              : e.intent === "kept"
                                ? "Not recorded: someone declared another intent first, which stays"
                                : "Recorded once the guest is a Server"}
                    </td>
                    <td>
                      {mayRemove(e.state) && (
                        <RowMenu
                          label={e.hostname || "Internal only"}
                          actions={[
                            ...(e.mode !== "internal" && mayChange(e.state)
                              ? [
                                  {
                                    label: "Check the Tunnel",
                                    onSelect: () => check(e),
                                  },
                                ]
                              : []),
                            ...(mayChange(e.state)
                              ? [
                                  {
                                    label: "Change…",
                                    onSelect: () => setChanging(e),
                                  },
                                ]
                              : []),
                            {
                              label: "Remove…",
                              danger: true,
                              onSelect: () => setRemoving(e),
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {adding && (
        <ExposeDialog
          path={path}
          guestName={guestName}
          onClose={() => setAdding(false)}
          onDone={() => {
            setAdding(false);
            load();
          }}
        />
      )}
      {changing && (
        <ExposeDialog
          path={`${path}/${changing.id}`}
          guestName={guestName}
          current={changing}
          onClose={() => setChanging(null)}
          onDone={() => {
            setChanging(null);
            load();
          }}
        />
      )}
      {removing && (
        <RemoveDialog
          path={`${path}/${removing.id}`}
          exposure={removing}
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            load();
          }}
        />
      )}
    </Panel>
  );
}

function ExposeDialog({
  path,
  guestName,
  current,
  onClose,
  onDone,
}: {
  path: string;
  guestName: string;
  /** The exposure being changed, if any. */
  current?: Exposure;
  onClose: () => void;
  onDone: () => void;
}) {
  const [value, setValue] = useState<ExposeInput>(() =>
      current
        ? {
            ...internalOnly,
            ...current,
            mode: current.mode as ExposeInput["mode"],
            confirmNoGroups: current.groups.length === 0,
          }
        : internalOnly,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit() {
    const problem = exposeProblem(value);
    if (problem) return setError(problem);
    setBusy(true);
    try {
      const e = await api<Exposure>(path, current ? "PUT" : "POST", value);
      if (e.state === "failed" || e.state === "unknown") setError(e.detail);
      else onDone();
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        current
          ? `Change ${current.hostname || "Internal Only"}`
          : `Expose ${guestName}`
      }
      onClose={onClose}
    >
      <p>
        Publishing needs the Exposure Review right, write access to the
        guest&apos;s Server and the proxy&apos;s own right. The intent is
        recorded in Network Paths.
        {current &&
          " Through the same proxy the resource is updated in place; Internal Only or another proxy removes it first."}
      </p>
      <ErrorBox error={error} />
      <ExposeFields value={value} onChange={setValue} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => void submit()}
        >
          {current
            ? "Save Change"
            : value.mode === "internal"
              ? "Record Internal Only"
              : "Publish"}
        </button>
      </div>
    </Modal>
  );
}

/** RemoveDialog takes an app down: the proxy removes its resource. The
 * hostname is typed to confirm. */
function RemoveDialog({
  path,
  exposure,
  onClose,
  onDone,
}: {
  path: string;
  exposure: Exposure;
  onClose: () => void;
  onDone: () => void;
}) {
  const name = exposure.hostname || "internal";
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit() {
    setBusy(true);
    try {
      await api(path, "DELETE");
      onDone();
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Remove ${name}`} onClose={onClose}>
      <p>
        {exposure.mode === "internal"
          ? "The record and the intent it recorded in Network Paths are withdrawn, unless someone changed that intent since."
          : "The proxy removes its resource, so the app is no longer reachable through it, and the intent it recorded in Network Paths is withdrawn unless someone changed it since. A removal that fails is reported and raises an alert."}
      </p>
      <ErrorBox error={error} />
      <Field label={`Type ${name} to Confirm`} required>
        <input value={typed} onChange={(e) => setTyped(e.target.value)} />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy || typed.trim() !== name}
          onClick={() => void submit()}
        >
          Remove
        </button>
      </div>
    </Modal>
  );
}
