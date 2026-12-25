// The tracker behind the header's executions button and the notice that says
// an execution finished (RunningExecutions.tsx). It lists the person's own
// waiting and running executions, on whatever page they are.
//
// It adds no way to read anything: it asks the Executions page's own API
// (GET /jobs and /jobs/{id}), which refuses or leaves out what the person
// may not see, and stops when it is refused. It adds no steady poll: it
// follows the live event stream (lib/live.ts) and reads again when an
// execution changes; only while the stream is down, or while a list of
// running ones is on screen, does it ask on a timer.
//
// A notice is given for what the person started in this tab or opened a
// window for. Their schedules' runs are in the list too, but do not
// interrupt.
import type { Change } from "../../lib/live";
import { active, type Job } from "./model";

export type Tracked = {
  /** on is false for people who may not read executions. */
  on: boolean;
  running: Job[];
  /** more says there are more than one read returns. */
  more: boolean;
  /** finished are those that ended while the app was open, newest first. */
  finished: Job[];
  /** notices are finished executions not dismissed yet, newest first. */
  notices: Job[];
};

export type TrackerEnv = {
  read: (path: string) => Promise<unknown>;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
  /** store keeps ids, never names, so a reload loses no notice. */
  load: (key: string) => string | null;
  save: (key: string, value: string) => void;
};

export const keepFinished = 8;
export const maxNotices = 3;
/** A change to one of ours is read soon; one to an unknown execution, which
 * may have been started elsewhere, is collected for a while. */
export const soon = 300,
  later = 10_000,
  retry = 15_000;

const none: Tracked = {
  on: false,
  running: [],
  more: false,
  finished: [],
  notices: [],
};
const refused = (e: unknown) => {
  const status = (e as { status?: number } | null)?.status;
  return status === 403 || status === 404;
};

export class ExecutionTracker {
  private now: Tracked = none;
  private listeners = new Set<() => void>();
  private user = "";
  private key = "";
  // turn tells an answer for a person or a start before this one apart.
  private turn = 0;
  // watched get a notice when they end; windows are open now.
  private watched = new Set<string>();
  private windows = new Map<string, number>();
  // foreign are executions read once and found not to be ours.
  private foreign = new Set<string>();
  private unknown = new Set<string>();
  private timer: unknown = null;
  private due = Infinity;
  private reading = false;
  private again = false;

  constructor(private env: TrackerEnv) {}

  snapshot = () => this.now;
  subscribe = (fn: () => void) => {
    this.listeners.add(fn);
    return () => void this.listeners.delete(fn);
  };
  private set(over: Partial<Tracked>) {
    this.now = { ...this.now, ...over };
    if (this.key)
      this.env.save(
        this.key,
        JSON.stringify({
          watched: [...this.watched].slice(-50),
          finished: this.now.finished.map((j) => j.id),
        }),
      );
    this.listeners.forEach((fn) => fn());
  }

  /** start follows a person's executions; id keeps two people's apart. */
  async start(username: string, id: string) {
    this.stop();
    this.user = username;
    this.key = "wmi-executions:" + id;
    const turn = this.turn;
    let kept: { watched?: unknown; finished?: unknown } = {};
    try {
      kept = JSON.parse(this.env.load(this.key) ?? "{}") ?? {};
    } catch {
      /* Nothing kept. */
    }
    const ids = (v: unknown) =>
      Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
    ids(kept.watched).forEach((x) => this.watched.add(x));
    this.set({ on: true });
    await this.read();
    // What had finished before a reload comes back without a notice.
    const before = await Promise.all(
      ids(kept.finished)
        .slice(0, keepFinished)
        .filter((x) => !this.now.finished.some((j) => j.id === x))
        .map((x) => this.one(x).catch(() => null)),
    );
    if (turn !== this.turn) return;
    this.finish(
      before.filter((j): j is Job => !!j && !active(j)),
      false,
    );
  }
  stop() {
    this.turn++;
    this.env.clearTimer(this.timer);
    this.timer = null;
    this.due = Infinity;
    this.reading = this.again = false;
    this.key = "";
    this.watched.clear();
    this.foreign.clear();
    this.unknown.clear();
    this.set(none);
  }

  /** started: this tab started an execution (lib/api.ts says so). */
  started(id: string) {
    if (!this.now.on) return;
    this.watched.add(id);
    this.schedule(0);
  }
  /** opened: a window shows the execution; call the result when it closes. */
  opened(id: string) {
    this.windows.set(id, (this.windows.get(id) ?? 0) + 1);
    this.dismiss(id);
    return () => {
      const left = (this.windows.get(id) ?? 1) - 1;
      if (left > 0) this.windows.set(id, left);
      else this.windows.delete(id);
    };
  }
  /** saw: a window read the execution. While it runs, its end is worth a
   * notice once the window is closed; seen finished, it is not. */
  saw(job: Job) {
    if (!this.now.on) return;
    if (active(job)) {
      if (this.watched.has(job.id)) return;
      this.watched.add(job.id);
      this.schedule(0);
    } else if (
      this.watched.delete(job.id) ||
      this.now.running.some((j) => j.id === job.id)
    )
      this.finish([job], false);
  }
  dismiss(id: string) {
    if (this.now.notices.some((j) => j.id === id))
      this.set({ notices: this.now.notices.filter((j) => j.id !== id) });
  }
  clear() {
    this.set({ finished: [], notices: [] });
  }

  /** refresh reads how far the running ones are, for a list on screen. */
  refresh() {
    if (this.now.on && this.now.running.length && !this.reading)
      this.schedule(0);
  }

  /** changed takes the event stream's changes; null means some were missed. */
  changed(batch: Change[] | null) {
    if (!this.now.on) return;
    if (!batch) return this.schedule(soon);
    for (const c of batch) {
      if (c.kind !== "job") continue;
      if (this.ours(c.id)) this.schedule(soon);
      else if (!this.foreign.has(c.id)) {
        this.unknown.add(c.id);
        this.schedule(later);
      }
    }
  }
  private ours = (id: string) =>
    this.watched.has(id) || this.now.running.some((j) => j.id === id);

  private schedule(ms: number) {
    const at = Date.now() + ms;
    if (this.timer !== null && at >= this.due) return;
    this.env.clearTimer(this.timer);
    this.due = at;
    this.timer = this.env.setTimer(() => {
      this.timer = null;
      this.due = Infinity;
      void this.read();
    }, ms);
  }
  private one = (id: string) =>
    this.env.read("/jobs/" + encodeURIComponent(id)) as Promise<Job>;

  /** read reads the list again, and what left it once by itself. */
  async read(): Promise<void> {
    if (!this.now.on) return;
    if (this.reading) {
      this.again = true;
      return;
    }
    this.reading = true;
    const turn = this.turn;
    const asked = [...this.unknown];
    this.unknown.clear();
    try {
      const page = (await this.env.read(
        "/jobs?state=pending,running&actor=" + encodeURIComponent(this.user),
      )) as { items: Job[]; nextCursor?: number };
      if (turn !== this.turn) return;
      // A Procedure's stages are in its own window.
      const own = page.items.filter((j) => !j.parentId);
      const listed = new Set(page.items.map((j) => j.id));
      const gone = [
        ...new Set([...this.now.running.map((j) => j.id), ...this.watched]),
      ].filter((id) => !listed.has(id));
      const ended: Job[] = [],
        others: Job[] = [];
      let failed = false;
      await Promise.all(
        gone.map(async (id) => {
          try {
            const job = await this.one(id);
            (active(job) ? others : ended).push(job);
          } catch (e) {
            // Deleted, or no longer theirs to see: forget it quietly.
            if (refused(e)) this.watched.delete(id);
            else {
              failed = true;
              const last = this.now.running.find((j) => j.id === id);
              if (last) others.push(last);
            }
          }
        }),
      );
      if (turn !== this.turn) return;
      for (const id of asked)
        if (!listed.has(id) && !this.ours(id)) this.foreign.add(id);
      if (this.foreign.size > 500)
        this.foreign = new Set([...this.foreign].slice(-250));
      this.set({
        running: [...own, ...others].sort((a, b) => b.sequence - a.sequence),
        more: !!page.nextCursor,
      });
      this.finish(ended, true);
      if (failed) this.schedule(retry);
    } catch (e) {
      if (turn !== this.turn) return;
      // Not theirs to read: nothing is shown and nothing asked again.
      if ((e as { status?: number } | null)?.status === 403) this.stop();
      else if (this.now.running.length || this.watched.size)
        this.schedule(retry);
    } finally {
      if (turn === this.turn) {
        this.reading = false;
        if (this.again) {
          this.again = false;
          this.schedule(soon);
        }
      }
    }
  }

  private finish(jobs: Job[], tell: boolean) {
    if (!jobs.length) return;
    const ids = new Set(jobs.map((j) => j.id));
    const news = jobs.filter(
      (j) => tell && this.watched.has(j.id) && !this.windows.has(j.id),
    );
    ids.forEach((id) => this.watched.delete(id));
    const at = (j: Job) => Date.parse(j.finishedAt ?? j.createdAt) || 0;
    this.set({
      running: this.now.running.filter((j) => !ids.has(j.id)),
      finished: [...jobs, ...this.now.finished.filter((j) => !ids.has(j.id))]
        .sort((a, b) => at(b) - at(a))
        .slice(0, keepFinished),
      notices: [
        ...news.sort((a, b) => at(b) - at(a)),
        ...this.now.notices,
      ].slice(0, maxNotices),
    });
  }
}
