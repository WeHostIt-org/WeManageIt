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
import { currentEdition } from "../../lib/edition";

export const defaultVantage: Vantage = {
  where: "",
  agents: [],
  any: 0,
  tag: "",
  quorum: "",
  secrets: false,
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
        {typeLabel(type)} monitors are checked by {currentEdition().product}{" "}
        only: agents cannot run them.
      </p>,
    );
  const agentOnly = agentOnlyTypes.includes(type);
  const live = (agents ?? []).filter((a) => a.state !== "revoked" && a.enabled);
  const where: Where = agentOnly ? "agents" : value.where;
  const chosen = value.agents.length > 0;
  return section(
    <>
      <p className="st-quiet st-vantage-intro">
        Approved uptime agents check monitors from their own networks. A monitor
        goes down only when its vantage points agree, so{" "}
        {currentEdition().product}'s own network trouble never reads as an
        outage; agents overrule {currentEdition().product}
        only when at least two of them, a majority, see it up.
        {live.length === 0 &&
          ` No agent runs uptime checks yet; until one does, ${currentEdition().product} checks alone.`}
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
                  Default: {currentEdition().product}, and agents once one runs
                  uptime checks
                </option>
                <option value="core">{currentEdition().product} only</option>
                <option value="core+agents">
                  {currentEdition().product} and agents
                </option>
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
          <label className="check">
            <input
              type="checkbox"
              checked={value.secrets}
              onChange={(e) => set({ secrets: e.target.checked })}
            />
            <span>
              Share this monitor's credentials with every agent that checks it
              <small>
                Passwords, tokens, headers, bodies and proxy passwords are sent
                to those servers, and anyone who controls one can read them.
                Without this, a monitor with credentials is checked only by
                agents marked trusted on the Vantage points page.
              </small>
            </span>
          </label>
          {value.secrets && (
            <p className="st-note" role="note">
              <span>
                This monitor's credentials will leave {currentEdition().product}{" "}
                for every agent that checks it. Prefer trusting specific agents
                instead.
              </span>
            </p>
          )}
        </>
      )}
    </>,
  );
}
