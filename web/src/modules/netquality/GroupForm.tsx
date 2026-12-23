// The form of a Network Quality group. What it would send is previewed as
// it changes; nothing is sent before it is saved.
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  formProblem,
  methodLabels,
  newGroup,
  topologyLabels,
  traffic,
  type Group,
  type GroupFields,
  type Method,
  type Preview,
  type Topology,
} from "./model";
import "./netquality.css";

type Server = { id: string; name: string; tags?: string[] | null };

const fieldsOf = (g: Group | null): GroupFields => {
  const from = { ...newGroup, ...(g ?? {}) };
  return Object.fromEntries(
    Object.keys(newGroup).map((k) => [k, from[k as keyof GroupFields]]),
  ) as GroupFields;
};

export function GroupForm({
  group,
  onClose,
  onSaved,
}: {
  group: Group | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState(() => fieldsOf(group)),
    [servers, setServers] = useState<Server[]>([]),
    [preview, setPreview] = useState<Preview | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<GroupFields>) => setF((x) => ({ ...x, ...p }));
  useEffect(() => {
    void api<Server[]>("/environments")
      .then(setServers)
      .catch((e) => setError(message(e)));
  }, []);
  const tags = [...new Set(servers.flatMap((s) => s.tags ?? []))].sort();
  const problem = formProblem({ ...f, name: f.name || "x" });
  const request = useRef(0);
  useEffect(() => {
    const id = ++request.current;
    setPreview(null);
    if (problem) return;
    const t = setTimeout(() => {
      api<Preview>("/network-quality/preview", "POST", {
        ...f,
        name: f.name || "x",
      })
        .then((p) => id === request.current && setPreview(p))
        .catch(() => {});
    }, 400);
    return () => clearTimeout(t);
  }, [f, problem]);
  async function save(e: FormEvent) {
    e.preventDefault();
    const wrong = formProblem(f);
    if (wrong) {
      setError(wrong);
      return;
    }
    setBusy(true);
    try {
      await api(
        "/network-quality/groups" + (group ? "/" + group.id : ""),
        group ? "PUT" : "POST",
        { ...f, revision: group?.revision ?? 0 },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const picks = (
    label: string,
    options: [string, string][],
    chosen: string[],
    change: (next: string[]) => void,
  ) => (
    <fieldset>
      <legend>{label}</legend>
      <div className="nq-picks">
        {options.length === 0 && <span className="muted">None yet</span>}
        {options.map(([id, name]) => (
          <label className="check" key={id}>
            <input
              type="checkbox"
              checked={chosen.includes(id)}
              onChange={(e) =>
                change(
                  e.target.checked
                    ? [...chosen, id]
                    : chosen.filter((x) => x !== id),
                )
              }
            />
            {name}
          </label>
        ))}
      </div>
    </fieldset>
  );
  const number = (
    label: string,
    key: {
      [K in keyof GroupFields]: GroupFields[K] extends number ? K : never;
    }[keyof GroupFields],
    min: number,
    max: number,
    hint?: string,
    step = 1,
  ) => (
    <Field label={label} hint={hint}>
      <input
        required
        type="number"
        min={min}
        max={max}
        step={step}
        value={f[key]}
        onChange={(e) => set({ [key]: Number(e.target.value) })}
      />
    </Field>
  );
  const list = servers.map((s): [string, string] => [s.id, s.name]);
  const serverSelect = (
    label: string,
    value: string,
    change: (id: string) => void,
  ) => (
    <Field label={label}>
      <select required value={value} onChange={(e) => change(e.target.value)}>
        <option value="">Choose a server</option>
        {list.map(([id, name]) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </select>
    </Field>
  );
  const without = <T,>(items: T[], i: number) =>
    items.filter((_, n) => n !== i);
  const replace = <T,>(items: T[], i: number, v: T) =>
    items.map((x, n) => (n === i ? v : x));
  return (
    <Modal
      title={group ? `Edit ${group.name}` : "New Network Group"}
      onClose={onClose}
      wide
    >
      <form onSubmit={(e) => void save(e)}>
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              maxLength={80}
              value={f.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Description (optional)">
            <input
              maxLength={500}
              value={f.description}
              onChange={(e) => set({ description: e.target.value })}
            />
          </Field>
          <Field
            label="Who Measures Whom"
            hint={
              f.topology === "full"
                ? "Every server measures every other. Past the most links below, a fixed sample that keeps every server in it."
                : f.topology === "hub"
                  ? "Every server and each hub measure each other."
                  : "Only the pairs you name."
            }
          >
            <select
              value={f.topology}
              onChange={(e) => set({ topology: e.target.value as Topology })}
            >
              {Object.entries(topologyLabels).map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Address To Use"
            hint="Each server's own address can be set under Servers."
          >
            <select
              value={f.prefer}
              onChange={(e) =>
                set({ prefer: e.target.value as GroupFields["prefer"] })
              }
            >
              <option value="private">Private Address First</option>
              <option value="public">Public Address First</option>
            </select>
          </Field>
        </div>
        {f.topology !== "custom" && (
          <div className="form-grid">
            {picks("Servers", list, f.members, (members) => set({ members }))}
            {picks(
              "Servers With These Tags",
              tags.map((t) => [t, t]),
              f.tags,
              (tags) => set({ tags }),
            )}
          </div>
        )}
        {f.topology === "hub" &&
          picks("Hubs", list, f.hubs, (hubs) => set({ hubs }))}
        {f.topology === "custom" && (
          <fieldset>
            <legend>Pairs</legend>
            {f.pairs.map((p, i) => (
              <div className="nq-row" key={i}>
                {serverSelect("First Server", p.a, (a) =>
                  set({ pairs: replace(f.pairs, i, { ...p, a }) }),
                )}
                {serverSelect("Second Server", p.b, (b) =>
                  set({ pairs: replace(f.pairs, i, { ...p, b }) }),
                )}
                <button
                  type="button"
                  aria-label={`Remove pair ${i + 1}`}
                  onClick={() => set({ pairs: without(f.pairs, i) })}
                >
                  <Trash2 size={16} aria-hidden="true" />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() => set({ pairs: [...f.pairs, { a: "", b: "" }] })}
            >
              <Plus size={16} aria-hidden="true" /> Add Pair
            </button>
          </fieldset>
        )}
        <fieldset>
          <legend>External Targets (Optional)</legend>
          <p className="help-text">
            Hosts outside{" "}
            {f.topology === "hub" ? "that every hub" : "that every server"}{" "}
            measures too, such as a provider&rsquo;s gateway. Measure only hosts
            you may probe.
          </p>
          {f.targets.map((t, i) => (
            <div className="nq-row" key={i}>
              <Field label="Target Name">
                <input
                  maxLength={80}
                  value={t.name}
                  placeholder="Upstream gateway"
                  onChange={(e) =>
                    set({
                      targets: replace(f.targets, i, {
                        ...t,
                        name: e.target.value,
                      }),
                    })
                  }
                />
              </Field>
              <Field label="Target Address">
                <input
                  required
                  value={t.address}
                  placeholder="gateway.example.com"
                  onChange={(e) =>
                    set({
                      targets: replace(f.targets, i, {
                        ...t,
                        address: e.target.value,
                      }),
                    })
                  }
                />
              </Field>
              <button
                type="button"
                aria-label={`Remove target ${i + 1}`}
                onClick={() => set({ targets: without(f.targets, i) })}
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              set({ targets: [...f.targets, { name: "", address: "" }] })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Target
          </button>
        </fieldset>
        <fieldset>
          <legend>Probes</legend>
          <div className="form-grid">
            <Field
              label="Method"
              hint={
                f.method === "udp"
                  ? "Needs agents started with -network-echo-port. External targets are measured with ICMP."
                  : f.method === "tcp"
                    ? "Times a connection; a refused one counts as an answer."
                    : "Needs the agent to be allowed to send ICMP."
              }
            >
              <select
                value={f.method}
                onChange={(e) => set({ method: e.target.value as Method })}
              >
                {Object.entries(methodLabels).map(([id, label]) => (
                  <option key={id} value={id}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            {f.method === "tcp" && number("TCP Port", "port", 1, 65535)}
            {number("Seconds Between Rounds", "intervalSeconds", 5, 60)}
            {number("Packets A Round", "count", 1, 20)}
            {f.method !== "tcp" &&
              number("Packet Size (Bytes)", "size", 0, 1400)}
            {number("Timeout (Milliseconds)", "timeoutMs", 100, 5000)}
            {number(
              "Most Links",
              "maxLinks",
              2,
              2000,
              "Both directions count.",
            )}
          </div>
          <p role="status" className="muted small">
            {problem
              ? problem + " to see what this would send."
              : preview
                ? `${preview.servers} servers, ${preview.links} links${preview.sampled ? ` sampled from ${preview.possible}` : ""}. The busiest server would send ${preview.packetsPerSecond.toFixed(1)} packets a second, about ${traffic(preview.bitsPerSecond)} both ways.`
                : "Working out what this would send…"}
          </p>
          {!!preview?.withoutProbes && (
            <p className="notice" role="note">
              {preview.withoutProbes === 1
                ? "One of these servers does"
                : `${preview.withoutProbes} of these servers do`}{" "}
              not run network probes yet: turn on Network Probes in the
              agent&rsquo;s options.
            </p>
          )}
        </fieldset>
        <fieldset>
          <legend>Degraded When</legend>
          <div className="form-grid">
            {number(
              "Loss From (Percent)",
              "warnLoss",
              0.1,
              100,
              undefined,
              0.1,
            )}
            {number(
              "Latency Over (Milliseconds)",
              "warnRttMs",
              0,
              60000,
              "95th percentile. 0 turns it off.",
              0.1,
            )}
            {number(
              "Jitter Over (Milliseconds)",
              "warnJitterMs",
              0,
              60000,
              "0 turns it off.",
              0.1,
            )}
            {number("Rounds Before Trouble", "breaches", 1, 20)}
            {number("Rounds Before Recovery", "recoveries", 1, 20)}
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={f.alerts}
              onChange={(e) => set({ alerts: e.target.checked })}
            />
            Raise Alerts
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={f.capturePaths}
              onChange={(e) => set({ capturePaths: e.target.checked })}
            />
            Capture Paths When A Link Changes
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={f.enabled}
              onChange={(e) => set({ enabled: e.target.checked })}
            />
            Measure This Group
          </label>
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : group ? "Save" : "Create Group"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
