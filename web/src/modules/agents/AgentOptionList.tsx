import { Badge } from "../../components/ui";
import {
  agentOptions,
  available,
  impliedBy,
  optionTags,
  withImplied,
  type AgentOption,
} from "./agentOptions";
import { HelpTip } from "../../components/HelpTip";

// AgentOptionList is the list of agent options with a checkbox, a plain
// explanation and tags each, for Change Agent Options and New Server.
export function AgentOptionList({
  ticked,
  onChange,
  current,
  method,
  onboarding = false,
  options = agentOptions,
  label = "Agent options",
}: {
  ticked: Set<string>;
  onChange: (next: Set<string>) => void;
  // current is what the agent reports; null when it does not (Unknown).
  current: Set<string> | null;
  // method is how the agent is installed: systemd, docker, kubernetes or
  // unknown.
  method: string;
  onboarding?: boolean;
  options?: AgentOption[];
  label?: string;
}) {
  function toggle(id: string, on: boolean) {
    const next = new Set(ticked);
    if (on) withImplied([id]).forEach((i) => next.add(i));
    else next.delete(id);
    onChange(next);
  }
  return (
    <ul className="agent-options" aria-label={label}>
      {options.map((o) => {
        const can = available(o, method);
        const on = can && ticked.has(o.id);
        const needed = on
          ? impliedBy(o.id, ticked).filter((n) => available(n, method))
          : [];
        return (
          <li key={o.id} className={can ? undefined : "unavailable"}>
            <label>
              <input
                type="checkbox"
                checked={on}
                disabled={!can || needed.length > 0}
                onChange={(e) => toggle(o.id, e.target.checked)}
              />
              <span className="agent-option-text">
                <strong>{o.name}</strong>
                <small>
                  <HelpTip as="span" doc="agents">
                    {o.about}
                  </HelpTip>
                  {needed.length > 0 &&
                    ` Needed by ${needed.map((n) => n.name).join(" and ")}.`}
                </small>
              </span>
              <span className="agent-option-tags">
                {optionTags(o, on, current, { method, onboarding }).map((t) => (
                  <Badge key={t.label} tone={t.tone}>
                    {t.label}
                  </Badge>
                ))}
              </span>
            </label>
          </li>
        );
      })}
    </ul>
  );
}
