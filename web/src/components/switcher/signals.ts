// The live line under a workspace's name in the switcher. Every line comes
// from what Core just answered this person: a read that fails, or that they
// have no right to, leaves the line out rather than guess. Dashboard,
// Overview, Docs, Security & Access and Artificial Intelligence have no
// single number worth a line, so they have none.
import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { inBackground } from "../../lib/loading";
import type { WorkspaceArea } from "../../lib/workspaces";

export type Signal = {
  // quiet is plain information: no icon, no colour.
  tone: "good" | "warn" | "bad" | "quiet";
  text: string;
};
export type Signals = Partial<Record<WorkspaceArea, Signal>>;

const count = (n: number, one: string, many = one + "s", more = false) =>
  `${n.toLocaleString()}${more ? "+" : ""} ${n === 1 && !more ? one : many}`;
const good = (text: string): Signal => ({ tone: "good", text }),
  warn = (text: string): Signal => ({ tone: "warn", text }),
  bad = (text: string): Signal => ({ tone: "bad", text }),
  quiet = (text: string): Signal => ({ tone: "quiet", text });

/** Facts are what the app already knows, so the switcher asks nothing more
 * for them. A field left out gives no line. */
export type Facts = {
  servers?: {
    ids: string[];
    health: Record<string, unknown>;
    failures: Record<string, string>;
  };
  sites?: number;
  shares?: number;
  plugins?: number;
  running?: number;
  waiting?: number;
};

export function factSignals(f: Facts): Signals {
  const out: Signals = {};
  if (f.servers?.ids.length) {
    const { ids, health, failures } = f.servers;
    const offline = ids.filter((id) => failures[id]).length,
      checked = ids.filter((id) => failures[id] || health[id]).length;
    if (offline)
      out.Infrastructure = warn(
        `${offline.toLocaleString()} of ${count(ids.length, "server")} offline`,
      );
    else if (checked === ids.length)
      out.Infrastructure = good(
        ids.length === 1
          ? "1 server online"
          : `All ${ids.length} servers online`,
      );
  }
  if (f.waiting)
    out.Automation = warn(count(f.waiting, "approval") + " waiting for you");
  else if (f.running) out.Automation = good(`${f.running} running now`);
  if (f.sites) out.Websites = quiet(count(f.sites, "website"));
  if (f.shares) out["File sharing"] = quiet(count(f.shares, "shared folder"));
  if (f.plugins !== undefined)
    out.Integrations = quiet(
      f.plugins ? count(f.plugins, "plugin") + " installed" : "No plugins yet",
    );
  return out;
}

type Source = {
  area: WorkspaceArea;
  path: string;
  // admin: Core answers administrators only, so others are not asked.
  admin?: boolean;
  read: (answer: any) => Signal | undefined;
};
const len = (x: unknown) => (Array.isArray(x) ? x.length : 0);

/** sources are the reads behind the other lines, one per workspace. */
export const sources: Source[] = [
  {
    area: "Backup & recovery",
    path: "/backup-policies",
    admin: true,
    read: (
      policies: { enabled: boolean; lastRun: { status: string } | null }[],
    ) => {
      const last = policies
        .filter((p) => p.enabled)
        .flatMap((p) => (p.lastRun ? [p.lastRun.status] : []));
      const n = (...states: string[]) =>
        last.filter((s) => states.includes(s)).length;
      if (n("failed", "interrupted"))
        return bad(count(n("failed", "interrupted"), "backup") + " failed");
      if (n("partial"))
        return warn(count(n("partial"), "backup") + " partly failed");
      if (!len(policies)) return quiet("No backup policies yet");
      return last.length && n("succeeded") === last.length
        ? good("Last backups succeeded")
        : undefined;
    },
  },
  {
    area: "Infrastructure as code",
    path: "/iac/overview",
    read: (o: { projects: number; running: number; failed24h: number }) =>
      o.failed24h
        ? bad(count(o.failed24h, "run") + " failed in 24 hours")
        : o.running
          ? good(`${o.running} running now`)
          : quiet(
              o.projects ? count(o.projects, "project") : "No projects yet",
            ),
  },
  {
    area: "Remote access",
    path: "/remote/sessions?state=live&limit=100",
    read: (list) =>
      quiet(
        len(list)
          ? count(len(list), "session", "sessions", len(list) >= 100) + " open"
          : "No sessions open",
      ),
  },
  {
    area: "Observe",
    path: "/observe/slos",
    read: (list: { standing: { state: string } | null }[]) => {
      const states = list.flatMap((s) =>
        s.standing ? [s.standing.state] : [],
      );
      const n = (s: string) => states.filter((x) => x === s).length;
      if (n("exhausted"))
        return bad(count(n("exhausted"), "SLO") + " out of budget");
      if (n("low")) return warn(count(n("low"), "SLO") + " low on budget");
      return states.length && n("healthy") === states.length
        ? good(
            states.length === 1
              ? "1 SLO within budget"
              : "All SLOs within budget",
          )
        : undefined;
    },
  },
  {
    area: "Status",
    path: "/uptime/overview",
    read: ({ counts: c }: { counts: Record<string, number> }) => {
      const total = c.total ?? 0;
      if (!total) return quiet("No monitors yet");
      if (c.down) return bad(count(c.down, "monitor") + " down");
      if (c.pending) return warn(count(c.pending, "monitor") + " retrying");
      return c.up === total
        ? good(total === 1 ? "1 monitor up" : `All ${total} monitors up`)
        : quiet(
            `${(c.up ?? 0).toLocaleString()} of ${count(total, "monitor")} up`,
          );
    },
  },
  {
    area: "Incidents",
    path: "/incidents?state=open&limit=100",
    read: (p: { items: unknown[]; next: number }) =>
      len(p.items)
        ? bad(count(len(p.items), "open incident", undefined, p.next > 0))
        : good("No open incidents"),
  },
  {
    area: "Notifications",
    path: "/notifications?tab=unread&limit=1",
    read: (i: { unread: number }) =>
      quiet(
        i.unread ? `${i.unread.toLocaleString()} unread` : "Nothing unread",
      ),
  },
  {
    area: "Web views",
    path: "/web-views/boards",
    read: (list) =>
      quiet(len(list) ? count(len(list), "board") : "No boards yet"),
  },
  {
    area: "Work",
    path: "/work/my-work",
    read: (w: { assigned: unknown[] | null }) =>
      quiet(
        len(w.assigned)
          ? count(len(w.assigned), "issue", "issues", len(w.assigned) >= 50) +
              " assigned to you"
          : "Nothing assigned to you",
      ),
  },
];

/** signalOf reads one answer. A shape it does not know gives no line. */
export function signalOf(s: Source, answer: unknown): Signal | undefined {
  try {
    return s.read(answer);
  } catch {
    return undefined;
  }
}

// What was read is kept for a short while, so opening the switcher twice in
// a row asks once. It is one person's: another person starts afresh.
const keepMs = 30_000;
let kept: { who: string; at: number; signals: Signals } | null = null;

/** useSignals reads the lines of the workspaces shown while the switcher is
 * open. */
export function useSignals(
  open: boolean,
  who: string,
  admin: boolean,
  available: readonly WorkspaceArea[],
): Signals {
  const [signals, setSignals] = useState<Signals>(() =>
    kept?.who === who ? kept.signals : {},
  );
  const areas = available.join("|");
  useEffect(() => {
    if (!open) return;
    if (kept?.who === who && Date.now() - kept.at < keepMs)
      return setSignals(kept.signals);
    let live = true;
    const mine = { who, at: Date.now(), signals: {} as Signals };
    void Promise.all(
      sources
        .filter((s) => available.includes(s.area) && (admin || !s.admin))
        .map(async (s) => {
          const answer = await inBackground(() => api(s.path)).catch(
            () => undefined,
          );
          const signal = answer === undefined ? undefined : signalOf(s, answer);
          if (signal) mine.signals[s.area] = signal;
        }),
    ).then(() => {
      if (!live) return;
      kept = mine;
      setSignals(mine.signals);
    });
    return () => {
      live = false;
    };
  }, [open, who, admin, areas]);
  return signals;
}
