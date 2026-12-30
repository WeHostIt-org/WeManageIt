// The figures behind a home page's widgets (homewidgets.tsx).
import type { EnvironmentHealth } from "../../lib/healthpoll";
import type { Me } from "../ai/model";

/** spending sums a person's AI use this month: what it cost, the tightest
 * limit over every provider, and the models it went to, dearest first. */
export function spending(
  me: Pick<Me, "usage" | "totals" | "limits">,
  most: number,
) {
  const caps = me.limits
    .filter((l) => !l.provider && l.capUsd !== null)
    .map((l) => l.capUsd!);
  const cap = caps.length ? Math.min(...caps) : null;
  const models = new Map<
    string,
    { name: string; cost: number; calls: number; priced: boolean }
  >();
  for (const u of me.usage) {
    const m = models.get(u.model) ?? {
      name: u.model,
      cost: 0,
      calls: 0,
      priced: false,
    };
    m.cost += u.costUsd;
    m.calls += u.calls;
    m.priced ||= u.unpricedCalls < u.calls;
    models.set(u.model, m);
  }
  const cost = me.totals.costUsd;
  return {
    cost,
    cap,
    used: cap === null ? 0 : cap > 0 ? Math.round((cost / cap) * 100) : 100,
    models: [...models.values()]
      .sort((a, b) => b.cost - a.cost || b.calls - a.calls)
      .slice(0, most),
  };
}

type PolicyLike = {
  name: string;
  enabled: boolean;
  lastRun: { status: string } | null;
};
type PolicyTone = "good" | "warn" | "bad" | "neutral";

const runs: Record<string, [PolicyTone, string]> = {
  succeeded: ["good", "Succeeded"],
  partial: ["warn", "Partly done"],
  failed: ["bad", "Failed"],
  interrupted: ["bad", "Interrupted"],
};
const order: PolicyTone[] = ["bad", "warn", "neutral", "good"];

/** policyRows are backup policies with their last run in words, the ones
 * that went wrong first. */
export function policyRows<P extends PolicyLike>(
  policies: P[],
  problems: boolean,
) {
  return policies
    .map((policy) => {
      const [tone, state]: [PolicyTone, string] = !policy.enabled
        ? ["neutral", "Off"]
        : !policy.lastRun
          ? ["neutral", "Never run"]
          : (runs[policy.lastRun.status] ?? ["neutral", "Running"]);
      return { policy, tone, state };
    })
    .filter((r) => !problems || r.tone === "bad" || r.tone === "warn")
    .sort(
      (a, b) =>
        order.indexOf(a.tone) - order.indexOf(b.tone) ||
        a.policy.name.localeCompare(b.policy.name),
    );
}

export type EnvRow = {
  id: string;
  name: string;
  state: "cluster" | "connected" | "unreachable" | "checking";
  running?: number;
  total?: number;
  /** The counts are from before it stopped answering, at this time. */
  stale?: boolean;
  at?: number;
};

/** estateRows are the environments with their last known health, the
 * unreachable ones first. */
export function estateRows(
  environments: { id: string; name: string; kind: string }[],
  checks: Record<string, EnvironmentHealth>,
  problems: boolean,
): EnvRow[] {
  return environments
    .map((e): EnvRow => {
      const c = checks[e.id];
      return {
        id: e.id,
        name: e.name,
        state:
          e.kind === "kubernetes"
            ? "cluster"
            : c?.failure
              ? "unreachable"
              : c?.health
                ? "connected"
                : "checking",
        running: c?.health?.running,
        total: c?.health?.containers,
        stale: !!c?.failure && !!c.health,
        at: c?.healthAt,
      };
    })
    .filter((r) => !problems || r.state === "unreachable")
    .sort(
      (a, b) =>
        Number(b.state === "unreachable") - Number(a.state === "unreachable"),
    );
}
