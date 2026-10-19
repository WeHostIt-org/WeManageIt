import type { ReactNode } from "react";
import { Field } from "../../components/ui";
import {
  agentOnlyTypes,
  coreOnlyTypes,
  quorumLabel,
  typeLabel,
  type Quorum,
  type Vantage,
  type VantageAgent,
  type Where,
} from "./model";

export const defaultVantage: Vantage = {
  where: "",
  agents: [],
  any: 0,
  tag: "",
  quorum: "",
};

// VantageFields chooses where a monitor is checked from: WeManageIt, the
// agents that run uptime checks, or both, by which agents, and how their
// answers agree before the monitor goes down.
export default function VantageFields({
  type,
  value,
  agents,
  section,
  onChange,
}: {
  type: string;
  value: Vantage;
  agents: VantageAgent[] | null;
  section: (children: ReactNode) => ReactNode;
  onChange: (v: Vantage) => void;
}) {
  const set = (patch: Partial<Vantage>) => onChange({ ...value, ...patch });
  if (coreOnlyTypes.includes(type))
    return section(
      <p className="st-quiet">
        {typeLabel(type)} monitors are checked by WeManageIt only: agents cannot
        run them.
      </p>,
    );
  const agentOnly = agentOnlyTypes.includes(type);
  const live = (agents ?? []).filter((a) => a.state !== "revoked");
  const where: Where = agentOnly ? "agents" : value.where;
  const chosen = value.agents.length > 0;
  return section(
    <>
      <p className="st-quiet st-vantage-intro">
        Agents started with <code>-uptime</code> check monitors from their own
        networks. A monitor goes down only when its vantage points agree, so
        WeManageIt's own network trouble never reads as an outage.
        {live.length === 0 &&
          " No agent runs uptime checks yet; until one does, WeManageIt checks alone."}
      </p>
      <div className="form-grid">
        <Field label="Check from">
          <select
            value={where}
            disabled={agentOnly}
            onChange={(e) => set({ where: e.target.value as Where })}
          >
            {agentOnly ? (
              <option value="agents">
                Agents only (only an agent can run this check)
              </option>
            ) : (
              <>
                <option value="">
                  Default: WeManageIt, and agents once one runs uptime checks
                </option>
                <option value="core">WeManageIt only</option>
                <option value="core+agents">WeManageIt and agents</option>
                <option value="agents">
                  Agents only (for what only they can reach)
                </option>
              </>
            )}
          </select>
        </Field>
        {where !== "core" && (
          <Field label="Agreement">
            <select
              value={value.quorum}
              onChange={(e) => set({ quorum: e.target.value as Quorum })}
            >
              <option value="">Default (Vantage points page)</option>
              {Object.entries(quorumLabel).map(([k, l]) => (
                <option key={k} value={k}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
        )}
      </div>
      {where !== "core" && (
        <>
          <fieldset className="st-vantage-mode">
            <legend className="sr-only">Which agents</legend>
            <label className="check">
              <input
                type="radio"
                checked={!chosen}
                onChange={() => set({ agents: [] })}
              />
              Any of the uptime agents
            </label>
            <label className="check">
              <input
                type="radio"
                checked={chosen}
                disabled={live.length === 0}
                onChange={() =>
                  live[0] && set({ agents: [live[0].id], any: 0, tag: "" })
                }
              />
              These servers
            </label>
          </fieldset>
          {chosen ? (
            <fieldset className="st-tag-pick">
              <legend className="sr-only">Servers that check it</legend>
              {live.map((a) => (
                <label key={a.id} className="check st-alerter">
                  <input
                    type="checkbox"
                    checked={value.agents.includes(a.id)}
                    onChange={(e) =>
                      set({
                        agents: e.target.checked
                          ? [...value.agents, a.id]
                          : value.agents.filter((x) => x !== a.id),
                      })
                    }
                  />
                  <span>
                    {a.name}
                    <small>
                      {a.state === "fresh" ? "fresh" : a.state}
                      {a.tags.length ? ` · ${a.tags.join(", ")}` : ""}
                    </small>
                  </span>
                </label>
              ))}
            </fieldset>
          ) : (
            <div className="form-grid">
              <Field
                label="How many"
                hint="0 uses the default. Each monitor keeps the same agents while they last."
              >
                <input
                  type="number"
                  min={0}
                  max={10}
                  value={value.any}
                  onChange={(e) => set({ any: Number(e.target.value) })}
                />
              </Field>
              <Field label="Only agents tagged" hint="Empty uses any agent.">
                <input
                  value={value.tag}
                  maxLength={40}
                  placeholder="europe"
                  onChange={(e) => set({ tag: e.target.value })}
                />
              </Field>
            </div>
          )}
        </>
      )}
    </>,
  );
}
