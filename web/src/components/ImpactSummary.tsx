import { useEffect, useState } from "react";
import { AlertTriangle } from "lucide-react";
import { api } from "../lib/api";
import type { Impact, ImpactItem } from "../modules/inventory/types";
import { assetHash, criticalityLabels } from "../modules/inventory/types";
import { formatTime } from "../lib/datetime";
import { byStack } from "./impactnames";

// How many names a group lists before "and N more".
const shown = 6;

// ImpactSummary shows the blast radius of a disruptive operation inside
// its confirmation (service map design §7.4). It loads with the dialog
// and gives up after 2 seconds: missing impact never blocks the action.
// It reports what the impact policy asks of the confirmation through
// onPolicy (typed confirmation, a reason).
export default function ImpactSummary({
  route,
  targets,
  operation,
  onPolicy,
}: {
  // route is the operation's request (method and actual path), or targets
  // with an operation.
  route?: { method: string; path: string };
  targets?: string[];
  operation?: string;
  onPolicy?: (policy: Impact["policy"], impact: Impact | null) => void;
}) {
  const [impact, setImpact] = useState<Impact | null>(null),
    [state, setState] = useState<"loading" | "ready" | "none">("loading");
  useEffect(() => {
    let live = true;
    const timer = setTimeout(() => {
      if (live && state === "loading") setState("none");
    }, 2000);
    api<Impact>(
      "/inventory/impact",
      "POST",
      route ? { route } : { targets, operation },
    )
      .then((i) => {
        if (!live) return;
        setImpact(i);
        setState("ready");
        onPolicy?.(i.policy, i);
      })
      .catch(() => live && setState("none"));
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [route?.method, route?.path, (targets ?? []).join(","), operation]);
  if (state === "loading")
    return (
      <p className="impact muted small" role="status">
        Checking what this affects…
      </p>
    );
  if (!impact)
    return (
      <p className="impact muted small" role="status">
        Impact unavailable.
      </p>
    );
  const groups: [string, ImpactItem[]][] = [
    ["Down", impact.down],
    ["Interrupted", impact.interrupted],
    ["Reduced Capacity", impact.reduced],
    ["At Risk", impact.atRisk],
    ["Unprotected", impact.unprotected],
    ["Will Alert", impact.willAlert],
    ["Provisioned By", impact.provisionedBy],
  ];
  const stacks = [...impact.targets, ...groups.flatMap(([, l]) => l)]
    .filter((i) => i.kind === "stack")
    .map((i) => i.name);
  const empty = groups.every(([, l]) => !l.length) && !impact.hidden;
  return (
    <section className="impact" aria-label="Impact">
      <h3>
        Impact
        {impact.highestCriticality > 0 && (
          <span className={"inv-crit c" + impact.highestCriticality}>
            <AlertTriangle size={13} aria-hidden="true" /> criticality{" "}
            {impact.highestCriticality} ·{" "}
            {criticalityLabels[impact.highestCriticality]} involved
          </span>
        )}
      </h3>
      {empty && (
        <p className="muted small">
          Nothing else in the inventory depends on this.
        </p>
      )}
      <dl>
        {groups
          .filter(([, l]) => l.length)
          .map(([label, list]) => (
            <div key={label}>
              <dt>
                {label} ({list.length})
              </dt>
              {byStack(list, stacks).map((g) => (
                <dd key={g.stack}>
                  {g.stack && <strong>{g.stack}: </strong>}
                  {g.items.slice(0, shown).map(({ item, name }, n) => (
                    <span key={item.id}>
                      {n > 0 && ", "}
                      <a
                        href={assetHash(item.id)}
                        title={g.stack ? `${item.name}: ${item.why}` : item.why}
                      >
                        {name}
                      </a>
                      {item.criticality ? (
                        <span className="muted"> (C{item.criticality})</span>
                      ) : null}
                    </span>
                  ))}
                  {g.items.length > shown && (
                    <span className="muted">
                      {" "}
                      and {g.items.length - shown} more
                    </span>
                  )}
                </dd>
              ))}
            </div>
          ))}
      </dl>
      {impact.hidden > 0 && (
        <p className="small">+ {impact.hidden} more you cannot see</p>
      )}
      {(impact.owners.length > 0 || impact.incidents.length > 0) && (
        <p className="small">
          {impact.owners.length > 0 && (
            <>Owners: {impact.owners.map((o) => o.name).join(", ")}</>
          )}
          {impact.onCall.length > 0 && (
            <> (on call: {impact.onCall.join(", ")})</>
          )}
          {impact.incidents.length > 0 && (
            <>
              {" "}
              · Open incidents:{" "}
              {impact.incidents.map((i) => i.number).join(", ")}
            </>
          )}
        </p>
      )}
      {impact.maintenance.length > 0 && (
        <p className="small">Maintenance: {impact.maintenance.join(", ")}</p>
      )}
      {impact.recentChanges.length > 0 && (
        <p className="small muted">
          Recent changes:{" "}
          {impact.recentChanges
            .slice(0, 3)
            .map((c) => `${c.assetName} ${c.change} ${formatTime(c.at)}`)
            .join("; ")}
        </p>
      )}
      {impact.incomplete && (
        <p className="small muted">
          The analysis stopped at its depth or size limit; there may be more.
        </p>
      )}
    </section>
  );
}

// ImpactGate is the impact panel plus the friction the impact policy asks
// for: typing the target's name, or giving a reason. ready says whether
// the confirm button may be pressed.
export function ImpactGate({
  route,
  targets,
  operation,
  name,
  onReady,
}: {
  route?: { method: string; path: string };
  targets?: string[];
  operation?: string;
  name: string;
  onReady: (ready: boolean, reason: string) => void;
}) {
  const [policy, setPolicy] = useState<Impact["policy"]>({
      typedConfirmation: false,
      requireReason: false,
    }),
    [typed, setTyped] = useState(""),
    [reason, setReason] = useState("");
  useEffect(() => {
    onReady(
      (!policy.typedConfirmation || typed === name) &&
        (!policy.requireReason || reason.trim().length > 0),
      reason,
    );
  }, [policy, typed, reason, name]);
  return (
    <>
      <ImpactSummary
        route={route}
        targets={targets}
        operation={operation}
        onPolicy={setPolicy}
      />
      {policy.typedConfirmation && (
        <label className="field">
          Type {name} to confirm
          <input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
          />
        </label>
      )}
      {policy.requireReason && (
        <label className="field">
          Reason (recorded)
          <input value={reason} onChange={(e) => setReason(e.target.value)} />
        </label>
      )}
    </>
  );
}
