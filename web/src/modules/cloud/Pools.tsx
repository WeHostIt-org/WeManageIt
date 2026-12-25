// Cloud pools (docs/CLOUD.md, "Pools"): groups of servers of one size on
// one connection, their autoscaling policy, what each would cost at its
// maximum against the connection's rails, and every decision the
// autoscaler took, including deciding not to act.
import { useEffect, useState, type FormEvent } from "react";
import { Archive, Pencil, Play, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { CARDS_QUERY } from "../../lib/tableCards";
import {
  BreakableName,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, Facts, Status } from "../../components/workspace";
import {
  emptyPool,
  eventLabels,
  eventTone,
  firstPage,
  modeHelp,
  modeLabels,
  modeTone,
  poolProblem,
  poolStatus,
  poolToInput,
  size,
  type Catalog,
  type Connection,
  type Pool,
  type PoolBudget,
  type PoolInput,
  type PoolBackend,
  type PoolMode,
  type ScaleEvent,
} from "./model";
import { loadProjects, type Project } from "../iac/api";

function usePhone() {
  const [phone, setPhone] = useState(
    () =>
      typeof window !== "undefined" && window.matchMedia(CARDS_QUERY).matches,
  );
  useEffect(() => {
    const m = window.matchMedia(CARDS_QUERY);
    const on = () => setPhone(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return phone;
}

export function PoolsTab({
  pools,
  conns,
  admin,
  onAdd,
  onEdit,
  onOpen,
  onChanged,
  setError,
}: {
  pools: Pool[];
  conns: Connection[];
  admin: boolean;
  onAdd: () => void;
  onEdit: (p: Pool) => void;
  onOpen: (p: Pool) => void;
  onChanged: () => Promise<void>;
  setError: (e: string) => void;
}) {
  const [all, setAll] = useState(false);
  const phone = usePhone();
  if (!pools.length)
    return (
      <Empty
        title="No Pools Yet"
        action={
          admin && conns.length ? (
            <button type="button" onClick={onAdd}>
              Add Pool
            </button>
          ) : undefined
        }
      >
        {admin
          ? conns.length
            ? "A pool keeps servers of one size between a least and a most number, and can scale on the load of its Servers."
            : "Add a provider connection first."
          : "An administrator adds pools here."}
      </Empty>
    );
  async function archive(p: Pool) {
    if (
      !(await confirmAction({
        title: `Archive Pool “${p.name}”?`,
        body: "The pool stops and is hidden. Nothing changes at the provider.",
        confirmLabel: "Archive Pool",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/cloud/pools/${p.id}/archive`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void onChanged();
  }
  const rows = firstPage(pools, phone, all);
  return (
    <>
      <TableWrap label="Cloud pools">
        <table>
          <thead>
            <tr>
              <th>POOL</th>
              <th>STATE</th>
              <th>SERVERS</th>
              <th>LAST DECISION</th>
              <th>MONTHLY</th>
              {admin && <th aria-label="Actions" />}
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => {
              const st = poolStatus(p);
              return (
                <tr key={p.id}>
                  <td>
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onOpen(p)}
                    >
                      <strong>
                        <BreakableName name={p.name} />
                      </strong>
                    </button>
                    <small>
                      {p.connection} · {p.type} · {p.location}
                    </small>
                  </td>
                  <td>
                    <Status tone={st.tone}>{st.label}</Status>
                    <small>
                      <Status tone={modeTone(p.mode)}>
                        {modeLabels[p.mode]}
                      </Status>
                      {p.scaleIn && " · Scale-In On"}
                    </small>
                    {p.backend === "iac" && (
                      <small>
                        Through IaC:{" "}
                        {p.iacTarget || "an environment you may not see"} (
                        {p.iacVariable})
                        {p.iacPending && " · Plan Waiting in IaC"}
                      </small>
                    )}
                    {p.state === "stopped" && p.stopReason && (
                      <small>
                        <BreakableName name={p.stopReason} />
                      </small>
                    )}
                  </td>
                  <td>
                    {p.size}
                    <small>
                      {p.minSize} to {p.maxSize}
                      {p.pending > 0 && ` · ${p.pending} on the way`}
                      {p.draining > 0 && ` · ${p.draining} draining`}
                    </small>
                  </td>
                  <td>
                    {p.decision ? (
                      <BreakableName name={p.decision} />
                    ) : (
                      <span className="muted">None yet</span>
                    )}
                    {p.evaluatedAt && (
                      <small>
                        <Ago at={p.evaluatedAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {p.monthly} {p.currency}
                    <small>
                      At most {p.atMax} {p.currency}
                    </small>
                  </td>
                  {admin && (
                    <td className="row-actions">
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={"Edit " + p.name}
                        onClick={() => onEdit(p)}
                      >
                        <Pencil size={16} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={"Archive " + p.name}
                        disabled={p.size > 0}
                        onClick={() => void archive(p)}
                      >
                        <Archive size={16} aria-hidden="true" />
                      </button>
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
      {rows.length < pools.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {pools.length}
          </button>
        </p>
      )}
      {admin && (
        <p className="panel-note">
          <button type="button" onClick={onAdd}>
            <Plus size={16} aria-hidden="true" /> Add Pool
          </button>
        </p>
      )}
    </>
  );
}

const minutes = (n: number) => (n === 1 ? "1 minute" : `${n} minutes`);

export function PoolDetail({
  pool: p,
  admin,
  onClose,
  onEdit,
  onChanged,
}: {
  pool: Pool;
  admin: boolean;
  onClose: () => void;
  onEdit: () => void;
  onChanged: () => Promise<void>;
}) {
  const [events, setEvents] = useState<ScaleEvent[] | null>(null),
    [error, setError] = useState(""),
    [all, setAll] = useState(false);
  const phone = usePhone();
  useEffect(() => {
    api<ScaleEvent[]>(`/cloud/pools/${p.id}/events`)
      .then(setEvents)
      .catch((e) => setError(message(e)));
  }, [p.id, p.version, p.evaluatedAt]);
  const [busy, setBusy] = useState(false);
  async function resume() {
    if (
      !(await confirmAction({
        title: `Resume Autoscaling for “${p.name}”?`,
        body: `It stopped because: ${p.stopReason} Resume only once you have looked at the cause. Its errors and waiting time are cleared.`,
        confirmLabel: "Resume Autoscaling",
      }))
    )
      return;
    setBusy(true);
    try {
      await api(`/cloud/pools/${p.id}/resume`, "POST");
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  const st = poolStatus(p);
  const rows = firstPage(events ?? [], phone, all);
  return (
    <Modal title={p.name} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p>
        <Status tone={st.tone}>{st.label}</Status>{" "}
        <Status tone={modeTone(p.mode)}>{modeLabels[p.mode]}</Status>{" "}
        <span className="muted">{modeHelp[p.mode]}</span>
      </p>
      {p.state === "stopped" && (
        <p className="notice" role="note">
          Autoscaling stopped: {p.stopReason}
        </p>
      )}
      {p.state === "stopped" && admin && (
        <p className="panel-note">
          <button type="button" disabled={busy} onClick={() => void resume()}>
            <Play size={16} aria-hidden="true" /> Resume Autoscaling
          </button>
        </p>
      )}
      <Facts
        items={[
          ["Connection", p.connection],
          ["Size", `${p.type} at ${p.location}`],
          ["Image", p.image],
          [
            "Servers",
            `${p.size} (${p.minSize} to ${p.maxSize}) · ${p.enrolled} enrolled`,
          ],
          [
            "Estimated Monthly",
            `${p.monthly} ${p.currency} now · ${p.atMax} ${p.currency} at most`,
          ],
          [
            "Scale Out",
            `${p.metric === "cpu" ? "CPU" : "Memory"} above ${p.outAbove}% for ${minutes(p.sustainMinutes)}, ${p.maxStep} at a time, then wait ${minutes(p.cooldownOutMinutes)}`,
          ],
          [
            "Scale In",
            p.scaleIn
              ? `Below ${p.inBelow}% for ${minutes(p.sustainMinutes)}, one empty server at a time after ${minutes(p.cooldownInMinutes)}, drained for ${minutes(p.drainMinutes)}`
              : "Off",
          ],
          ["Signal", p.signal || "—"],
        ]}
      />
      <h3>Decisions</h3>
      {events && !events.length && <p className="muted">None yet.</p>}
      {events && events.length > 0 && (
        <TableWrap label="Pool decisions">
          <table>
            <thead>
              <tr>
                <th>WHEN</th>
                <th>DECISION</th>
                <th>WHY</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((e) => (
                <tr key={e.id}>
                  <td>
                    <Ago at={e.at} />
                    <small>{e.actor}</small>
                  </td>
                  <td>
                    <Status tone={eventTone(e.action)}>
                      {eventLabels[e.action]}
                      {e.count > 0 && ` ${e.count}`}
                    </Status>
                    {e.mode && e.action !== "change" && (
                      <small>{modeLabels[e.mode as PoolMode] ?? e.mode}</small>
                    )}
                  </td>
                  <td>
                    <BreakableName name={e.reason} />
                    {e.signal && (
                      <small>
                        <BreakableName name={e.signal} />
                      </small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {events && rows.length < events.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {events.length}
          </button>
        </p>
      )}
      <div className="form-actions">
        {admin && (
          <button type="button" onClick={onEdit}>
            <Pencil size={16} aria-hidden="true" /> Edit Pool
          </button>
        )}
        <button
          type="button"
          className="primary"
          onClick={() => {
            onClose();
            void onChanged();
          }}
        >
          Close
        </button>
      </div>
    </Modal>
  );
}

export function PoolDialog({
  pool,
  conns,
  onClose,
  onSaved,
}: {
  pool: Pool | null;
  conns: Connection[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [v, setV] = useState<PoolInput>(() =>
      pool ? poolToInput(pool) : emptyPool(conns[0]?.id ?? ""),
    ),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [budget, setBudget] = useState<PoolBudget | null>(null),
    [projects, setProjects] = useState<Project[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<PoolInput>) => setV((x) => ({ ...x, ...p }));
  // IaC environments a pool may scale through: OpenTofu and Terraform ones
  // of the projects you may see (none in editions without IaC).
  useEffect(() => {
    loadProjects()
      .then(setProjects)
      .catch(() => setProjects([]));
  }, []);
  const iacEnvironments = (projects ?? [])
    .filter((p) => p.tool !== "ansible")
    .flatMap((p) =>
      (p.environments ?? []).map((e) => ({
        id: e.id,
        name: p.name + " / " + e.name,
      })),
    );
  const conn = conns.find((c) => c.id === v.connection);
  useEffect(() => {
    if (!v.connection) return;
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${v.connection}/catalog`)
      .then((c) => {
        setCatalog(c);
        if (!pool) {
          const t = c.types.find((x) => x.allowed && !x.deprecated);
          set({
            type: t?.id ?? "",
            location: c.locations[0]?.id ?? "",
            image: c.images[0]?.id ?? "",
          });
        }
      })
      .catch((e) => setError(message(e)));
  }, [v.connection]);
  // The estimate follows what changes the cost: size, location, most.
  useEffect(() => {
    if (!v.connection || !v.type || !v.location || v.maxSize < 1) return;
    const t = setTimeout(() => {
      api<PoolBudget>(
        "/cloud/pools/estimate" + (pool ? `?pool=${pool.id}` : ""),
        "POST",
        v,
      )
        .then(setBudget)
        .catch(() => setBudget(null));
    }, 250);
    return () => clearTimeout(t);
  }, [v.connection, v.type, v.location, v.image, v.maxSize]);
  const allowed = (catalog?.types ?? []).filter(
    (t) => (t.allowed && !t.deprecated) || t.id === v.type,
  );
  const problem = poolProblem(v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (pool) await api(`/cloud/pools/${pool.id}`, "PUT", v);
      else await api("/cloud/pools", "POST", v);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const num = (k: keyof PoolInput) => (e: { target: { value: string } }) =>
    set({ [k]: Number(e.target.value) } as Partial<PoolInput>);
  return (
    <Modal
      title={pool ? "Edit Pool " + pool.name : "Add Pool"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field
          label="Name"
          hint="Lower-case letters, digits and hyphens. Its servers are named after it."
        >
          <input
            className="mono"
            value={v.name}
            maxLength={32}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => set({ name: e.target.value })}
            required
          />
        </Field>
        {!pool && (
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
        )}
        <Field
          label="Scales Through"
          hint={
            pool
              ? "A pool keeps how it scales."
              : "Cloud creates and destroys the servers itself. IaC asks an OpenTofu or Terraform environment for a plan with the new number of servers, which you review and apply in IaC."
          }
        >
          <select
            value={v.backend}
            disabled={!!pool}
            onChange={(e) => set({ backend: e.target.value as PoolBackend })}
          >
            <option value="cloud">Cloud</option>
            <option value="iac" disabled={iacEnvironments.length === 0}>
              Infrastructure As Code
            </option>
          </select>
        </Field>
        {v.backend === "iac" && (
          <fieldset>
            <legend>Infrastructure As Code</legend>
            <p className="help-text">
              The pool&apos;s servers are the ones this environment&apos;s
              built-in state holds on the connection. Its plans act as you and
              never apply by themselves; the pool waits while one is waiting.
            </p>
            <Field label="IaC Environment">
              <select
                value={v.iacEnvironmentId}
                onChange={(e) => set({ iacEnvironmentId: e.target.value })}
                required
              >
                <option value="">Choose an Environment</option>
                {iacEnvironments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Count Variable"
              hint="The Terraform variable that holds the number of servers, such as server_count."
            >
              <input
                className="mono"
                value={v.iacVariable}
                maxLength={128}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => set({ iacVariable: e.target.value })}
                required
              />
            </Field>
          </fieldset>
        )}
        <Field label="Size">
          <select
            value={v.type}
            onChange={(e) => set({ type: e.target.value })}
          >
            {allowed.map((t) => (
              <option key={t.id} value={t.id}>
                {t.id} · {size(t)}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Location">
          <select
            value={v.location}
            onChange={(e) => set({ location: e.target.value })}
          >
            {(catalog?.locations ?? []).map((l) => (
              <option key={l.id} value={l.id}>
                {l.id} · {l.name}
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
        <fieldset>
          <legend>Size of the Pool</legend>
          <Field label="Least Servers">
            <input
              type="number"
              min={0}
              max={100}
              value={v.minSize}
              onChange={num("minSize")}
            />
          </Field>
          <Field label="Most Servers">
            <input
              type="number"
              min={1}
              max={100}
              value={v.maxSize}
              onChange={num("maxSize")}
            />
          </Field>
        </fieldset>
        {budget && conn && (
          <>
            <Facts
              items={[
                [
                  "At Most Servers",
                  budget.atMax
                    ? `${budget.atMax} ${budget.currency}/month (${budget.unitMonthly} each)`
                    : "Unknown",
                ],
                [
                  "Rest of the Connection",
                  `${budget.othersServers} servers · ${budget.othersMonthly} ${budget.currency}/month`,
                ],
                [
                  "Connection Rails",
                  `${budget.maxServers} servers · ${budget.maxMonthly} ${budget.currency}/month`,
                ],
              ]}
            />
            {budget.problem && (
              <p className="notice" role="alert">
                {budget.problem}
              </p>
            )}
          </>
        )}
        <fieldset>
          <legend>Autoscaling</legend>
          <Field label="Mode">
            <select
              value={v.mode}
              onChange={(e) => set({ mode: e.target.value as PoolMode })}
            >
              {(Object.keys(modeLabels) as PoolMode[]).map((m) => (
                <option key={m} value={m}>
                  {modeLabels[m]}: {modeHelp[m]}
                </option>
              ))}
            </select>
          </Field>
          {v.mode === "act" && (
            <p className="notice" role="note">
              Act creates servers without an approval, within the connection's
              rails, and spends money.
            </p>
          )}
          {(v.mode === "propose" || v.mode === "act") && !conn?.actions && (
            <p className="notice" role="note">
              This connection does not allow changes.
            </p>
          )}
          <Field label="Scale On">
            <select
              value={v.metric}
              onChange={(e) =>
                set({ metric: e.target.value as PoolInput["metric"] })
              }
            >
              <option value="cpu">CPU Use</option>
              <option value="memory">Memory Use</option>
            </select>
          </Field>
          <Field label="Scale Out Above (%)">
            <input
              type="number"
              min={1}
              max={100}
              value={v.outAbove}
              onChange={num("outAbove")}
            />
          </Field>
          <Field
            label="Scale In Below (%)"
            hint="At least 20 points below Scale Out Above."
          >
            <input
              type="number"
              min={0}
              max={99}
              value={v.inBelow}
              onChange={num("inBelow")}
            />
          </Field>
          <Field
            label="Signal Lasts (Minutes)"
            hint="Every minute of this window must agree, from fresh samples of every Server in the pool."
          >
            <input
              type="number"
              min={5}
              max={60}
              value={v.sustainMinutes}
              onChange={num("sustainMinutes")}
            />
          </Field>
          <Field label="Wait After a Scale-Out (Minutes)">
            <input
              type="number"
              min={5}
              max={1440}
              value={v.cooldownOutMinutes}
              onChange={num("cooldownOutMinutes")}
            />
          </Field>
          <Field label="Most Servers Added at Once">
            <input
              type="number"
              min={1}
              max={5}
              value={v.maxStep}
              onChange={num("maxStep")}
            />
          </Field>
        </fieldset>
        <fieldset>
          <legend>Scale In</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={v.scaleIn}
              onChange={(e) => set({ scaleIn: e.target.checked })}
            />
            Scale In (destroy empty servers this pool created)
          </label>
          {v.scaleIn && (
            <p className="notice" role="note">
              The pool destroys one empty server at a time, after draining it. A
              server with containers, volumes, protection or no fresh state is
              never destroyed. Turning this on needs the Destroy Cloud Servers
              right.
            </p>
          )}
          {v.scaleIn && !conn?.destroy && (
            <p className="notice" role="note">
              This connection does not allow destroying servers.
            </p>
          )}
          <Field label="Wait Before a Scale-In (Minutes)">
            <input
              type="number"
              min={15}
              max={1440}
              value={v.cooldownInMinutes}
              onChange={num("cooldownInMinutes")}
            />
          </Field>
          <Field label="Drain For (Minutes)">
            <input
              type="number"
              min={5}
              max={1440}
              value={v.drainMinutes}
              onChange={num("drainMinutes")}
            />
          </Field>
        </fieldset>
        {problem && (
          <p className="help-text" role="status">
            {problem}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={busy || !!problem || !!budget?.problem}
          >
            {pool ? "Save Pool" : "Add Pool"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
