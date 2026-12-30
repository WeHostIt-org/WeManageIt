// Create Server (docs/CLOUD.md, "Creating a server"): one page with every
// choice, and a summary beside it that says what it costs and whether the
// connection's limits allow it. The API checks the same request before
// anything is asked for, so the summary tells what would be refused.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, SectionTitle } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { formatTags, parseTags, resourceName } from "./account";
import type { FirewallTemplate, Resource } from "./account";
import {
  HOST_NAME,
  memory,
  noExtras,
  size,
  ttlChoices,
  type Catalog,
  type Connection,
  type CreateInput,
  type Extras,
  type Plan,
  type Settings,
} from "./model";

type Named = { id: string; name: string };

/** useChoices reads what a new server can be given on a connection. */
export function useChoices(connection: string) {
  const [resources, setResources] = useState<Resource[]>([]),
    [templates, setTemplates] = useState<FirewallTemplate[]>([]),
    [flows, setFlows] = useState<Named[]>([]);
  useEffect(() => {
    if (!connection) return;
    setResources([]);
    api<{ resources: Resource[] }>("/cloud/resources?provider=" + connection)
      .then((r) => setResources(r.resources))
      .catch(() => setResources([]));
  }, [connection]);
  useEffect(() => {
    api<FirewallTemplate[]>("/cloud/firewall-templates")
      .then(setTemplates)
      .catch(() => setTemplates([]));
    // Only administrators run Flows, and not every edition has them.
    api<Named[]>("/flows")
      .then(setFlows)
      .catch(() => setFlows([]));
  }, []);
  return {
    templates,
    flows,
    networks: resources.filter((r) => r.kind === "network"),
    keys: resources.filter((r) => r.kind === "ssh-key"),
  };
}

export type Choices = ReturnType<typeof useChoices>;

/** NetworkFields and LabelFields are shared by Create Server and a pool. */
export function NetworkFields({
  v,
  set,
  choices,
}: {
  v: Extras;
  set: (p: Partial<Extras>) => void;
  choices: Choices;
}) {
  return (
    <>
      <div className="form-grid">
        <Field
          label="Firewall Template"
          hint="Covers the server from its first boot."
        >
          <select
            value={v.firewallTemplate}
            onChange={(e) => set({ firewallTemplate: e.target.value })}
          >
            <option value="">None</option>
            {choices.templates.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Private Network">
          <select
            value={v.network}
            onChange={(e) => set({ network: e.target.value })}
          >
            <option value="">None</option>
            {choices.networks.map((n) => (
              <option key={n.id} value={n.id}>
                {resourceName(n)}
                {n.detail && ` (${n.detail})`}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <fieldset>
        <legend>SSH Keys</legend>
        {choices.keys.length === 0 && (
          <p className="muted">
            The account has none. The agent does not need one.
          </p>
        )}
        {choices.keys.map((k) => (
          <label className="check" key={k.id}>
            <input
              type="checkbox"
              checked={v.sshKeys.includes(k.id)}
              onChange={(e) =>
                set({
                  sshKeys: e.target.checked
                    ? [...v.sshKeys, k.id]
                    : v.sshKeys.filter((x) => x !== k.id),
                })
              }
            />
            {resourceName(k)}
          </label>
        ))}
      </fieldset>
    </>
  );
}

export function FlowField({
  v,
  set,
  choices,
}: {
  v: Extras;
  set: (p: Partial<Extras>) => void;
  choices: Choices;
}) {
  return (
    <Field label="Run a Flow" hint="Also runs before the server is destroyed.">
      <select
        value={v.flowId}
        onChange={(e) => set({ flowId: e.target.value })}
      >
        <option value="">None</option>
        {v.flowId && !choices.flows.some((f) => f.id === v.flowId) && (
          <option value={v.flowId}>The one chosen now</option>
        )}
        {choices.flows.map((f) => (
          <option key={f.id} value={f.id}>
            {f.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

export function LabelFields({
  v,
  set,
  tags,
  setTags,
}: {
  v: Extras;
  set: (p: Partial<Extras>) => void;
  /** tags is the text as typed; the form reads it with parseTags. */
  tags: string;
  setTags: (t: string) => void;
}) {
  const { problem } = parseTags(tags);
  const text = (key: "role" | "customer" | "game", label: string) => (
    <Field label={label}>
      <input
        value={v[key]}
        maxLength={80}
        onChange={(e) => set({ [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <div className="form-grid">
      {text("role", "Role")}
      {text("customer", "Customer")}
      {text("game", "Game")}
      <Field
        label="Tags"
        hint="Written name=value. The provider sees them."
        keepHint
        error={problem || undefined}
      >
        <input
          value={tags}
          placeholder="env=production, team=games"
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setTags(e.target.value)}
        />
      </Field>
    </div>
  );
}

export function CreateServer({
  conns,
  settings,
  query,
  onClose,
  onCreated,
}: {
  conns: Connection[];
  settings: Settings;
  /** query holds what a link, such as the assistant's, filled in. */
  query: URLSearchParams;
  onClose: () => void;
  onCreated: () => void;
}) {
  const [v, setV] = useState<CreateInput>(() => ({
      ...noExtras(),
      connection:
        conns.find((c) => c.id === query.get("connection"))?.id ??
        conns[0]?.id ??
        "",
      name: query.get("name") ?? "",
      type: query.get("type") ?? "",
      location: query.get("location") ?? "",
      image: query.get("image") ?? "",
      count: 1,
      ttlHours: 0,
    })),
    [tags, setTags] = useState(""),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [plan, setPlan] = useState<{ ok?: Plan; problem?: string } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<CreateInput>) => setV((x) => ({ ...x, ...p }));
  const choices = useChoices(v.connection);
  useEffect(() => {
    if (!v.connection) return;
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${v.connection}/catalog`)
      .then((c) => {
        setCatalog(c);
        // What was chosen, or linked, stays where this account has it.
        setV((x) => {
          const location =
            c.locations.find((l) => l.id === x.location)?.id ??
            c.locations[0]?.id ??
            "";
          return {
            ...x,
            location,
            image:
              c.images.find((i) => i.id === x.image)?.id ??
              c.images[0]?.id ??
              "",
            type:
              offered(c, location).find((t) => t.id === x.type)?.id ??
              offered(c, location)[0]?.id ??
              "",
            network: "",
            sshKeys: [],
          };
        });
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [v.connection]);
  const conn = conns.find((c) => c.id === v.connection);
  const sizes = catalog ? offered(catalog, v.location) : [];
  const chosen = sizes.find((t) => t.id === v.type);
  const read = parseTags(tags);
  const nameOk = HOST_NAME.test(v.name);
  const input = { ...v, tags: read.tags };
  const ready = !!conn && nameOk && !!chosen && !!v.image && !read.problem;
  const key = JSON.stringify(input);
  // The API's own answer on the request as it stands; nothing is asked for.
  useEffect(() => {
    setPlan(null);
    if (!ready) return;
    let live = true;
    const t = setTimeout(() => {
      api<Plan>("/cloud/servers", "POST", { ...input, check: true })
        .then((ok) => live && setPlan({ ok }))
        .catch((e) => live && setPlan({ problem: message(e) }));
    }, 400);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [key, ready]);
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/cloud/servers", "POST", input);
      onCreated();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const price = chosen
    ? Number(chosen.prices[v.location]) * Math.max(1, v.count)
    : 0;
  const place = catalog?.locations.find((l) => l.id === v.location);
  const image = catalog?.images.find((i) => i.id === v.image);
  const checks: [boolean, ReactNode][] = conn
    ? [
        [
          conn.created + v.count <= conn.maxServers,
          `Server ${conn.created + v.count} of ${conn.maxServers}`,
        ],
        [
          Number(conn.createdMonthly) + price <= Number(conn.maxMonthly),
          `${(Number(conn.createdMonthly) + price).toFixed(2)} of ${conn.maxMonthly} ${conn.currency} a month`,
        ],
      ]
    : [];
  return (
    <>
      <SectionTitle
        helpDoc="cloud"
        eyebrow="CLOUD"
        title="Create Server"
        description="Nothing is asked of the provider until you choose Create Server."
        keepDescription
        action={
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        }
      />
      <ErrorBox error={error} />
      {catalog && !catalog.readAt && (
        <p className="notice" role="note">
          The connection&apos;s catalog has not been read yet. Read Now on the
          Providers tab reads it.
        </p>
      )}
      <form className="cl-create" onSubmit={create}>
        <div>
          <Panel title="Server">
            <div className="form-grid">
              <Field label="Connection">
                <select
                  value={v.connection}
                  onChange={(e) => set({ connection: e.target.value })}
                >
                  {conns.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Image">
                <select
                  value={v.image}
                  onChange={(e) => set({ image: e.target.value })}
                >
                  {(catalog?.images ?? []).map((i) => (
                    <option key={i.id} value={i.id}>
                      {i.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                label="Name"
                keepHint
                hint="The agent enrols under this name. Lower-case letters, digits and hyphens."
              >
                <input
                  className="mono"
                  value={v.name}
                  maxLength={63}
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={v.name !== "" && !nameOk}
                  onChange={(e) => set({ name: e.target.value })}
                  required
                />
              </Field>
              <Field
                label="How Many"
                keepHint
                hint={
                  v.count > 1
                    ? `Named ${v.name || "name"}-1 to ${v.name || "name"}-${v.count}.`
                    : "Up to 10."
                }
              >
                <input
                  type="number"
                  min={1}
                  max={10}
                  value={v.count}
                  onChange={(e) =>
                    set({
                      count: Math.min(
                        10,
                        Math.max(1, Math.floor(Number(e.target.value)) || 1),
                      ),
                    })
                  }
                />
              </Field>
            </div>
          </Panel>
          <Panel
            title="Size"
            detail="Only sizes within the connection's limits, cheapest first."
            flush
            action={
              <>
                <select
                  aria-label="Location"
                  value={v.location}
                  onChange={(e) => {
                    const location = e.target.value;
                    const there = catalog ? offered(catalog, location) : [];
                    set({
                      location,
                      type:
                        there.find((t) => t.id === v.type)?.id ??
                        there[0]?.id ??
                        "",
                    });
                  }}
                >
                  {(catalog?.locations ?? []).map((l) => (
                    <option key={l.id} value={l.id}>
                      {l.name} ({l.id})
                    </option>
                  ))}
                </select>
                <AIHelperButton
                  helper="cloud_sizes"
                  node="infrastructure/cloud"
                />
              </>
            }
          >
            <fieldset className="cl-sizes" aria-label="Size">
              {sizes.map((t) => (
                <label key={t.id}>
                  <input
                    type="radio"
                    name="size"
                    checked={t.id === v.type}
                    onChange={() => set({ type: t.id })}
                  />
                  <strong>{t.id}</strong>
                  <span>{t.vcpus} vCPU</span>
                  <span>
                    {memory(t.memoryMb)}, {t.diskGb} GB disk
                  </span>
                  <span>
                    {t.prices[v.location]} {catalog?.currency} a month
                  </span>
                </label>
              ))}
            </fieldset>
            {catalog?.readAt && !sizes.length && (
              <p className="panel-note muted">
                No size here is within the connection&apos;s limits.
              </p>
            )}
          </Panel>
          <Panel title="Network and Access">
            <NetworkFields v={v} set={set} choices={choices} />
          </Panel>
          <Panel title="After It Is Ready">
            <div className="form-grid">
              <FlowField v={v} set={set} choices={choices} />
              <Field
                label="Destroy It After"
                hint="For drills, tests and CI runners."
              >
                <select
                  value={v.ttlHours}
                  disabled={!conn?.destroy}
                  onChange={(e) => set({ ttlHours: Number(e.target.value) })}
                >
                  {ttlChoices.map(([hours, label]) => (
                    <option key={hours} value={hours}>
                      {label}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            {v.ttlHours > 0 && (
              <p>
                WeManageIt destroys the server and its disk by itself when the
                time is up. The time starts when you ask for it.
              </p>
            )}
          </Panel>
          <Panel
            title="Labels"
            detail="Costs can be grouped by these. Role, customer and game stay in WeManageIt."
          >
            <LabelFields v={v} set={set} tags={tags} setTags={setTags} />
          </Panel>
        </div>
        <div className="cl-summary">
          <Panel title="Summary">
            <p className="cl-price">
              {chosen ? `${price.toFixed(2)} ${conn?.currency}` : "—"}
              <small>a month, before tax</small>
            </p>
            <Facts
              items={[
                [
                  v.count > 1 ? "Servers" : "Server",
                  v.count > 1
                    ? `${v.count}, ${v.name || "not named yet"}`
                    : v.name || "Not named yet",
                ],
                ["Size", chosen ? `${chosen.id}, ${size(chosen)}` : "—"],
                ["Location", place?.name ?? "—"],
                ["Image", image?.name ?? "—"],
                ...(formatTags(read.tags)
                  ? [["Tags", formatTags(read.tags)] as [string, string]]
                  : []),
              ]}
            />
            <ul className="cl-checks" aria-live="polite">
              {chosen &&
                checks.map(([ok, text], i) => (
                  <li key={i}>
                    <Status tone={ok ? "good" : "bad"}>{text}</Status>
                  </li>
                ))}
              {settings.approveCreate && (
                <li>
                  <Status tone="warn">Someone must approve it</Status>
                </li>
              )}
              {settings.baseline && (
                <li>
                  <Status tone="good">Hardened on its first boot</Status>
                </li>
              )}
              {plan?.problem && (
                <li>
                  <Status tone="bad">{plan.problem}</Status>
                </li>
              )}
            </ul>
            <button
              type="submit"
              className="primary"
              disabled={busy || !ready || !!plan?.problem}
            >
              {v.count > 1 ? `Create ${v.count} Servers` : "Create Server"}
            </button>
          </Panel>
        </div>
      </form>
    </>
  );
}

/** offered lists the sizes a location has within the rails, cheapest
 * first. */
export const offered = (c: Catalog, location: string) =>
  c.types
    .filter((t) => t.allowed && !t.deprecated && Number(t.prices[location]) > 0)
    .sort((a, b) => Number(a.prices[location]) - Number(b.prices[location]));
