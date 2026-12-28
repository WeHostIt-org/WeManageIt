// Kill Switches (docs/KILL-SWITCHES.md): what Core answers and the words
// the page puts on it.

export type Switch = {
  id: string;
  title: string;
  description: string;
  inAll: boolean;
  page?: string;
  stopped: boolean;
  running: number;
  stoppedBy?: string;
  stoppedAt?: string;
  reason?: string;
};

export type Work = {
  jobId: string;
  label: string;
  actor: string;
  state: "stopping" | "finishing" | "unstopped";
  why?: string;
  startedAt?: string;
  canStop: boolean;
};

export type KillEvent = {
  id: string;
  stop: boolean;
  whole: boolean;
  switches: string[];
  titles: string[];
  actor: string;
  at: string;
  reason: string;
  reasonBy?: string;
};

export type View = {
  switches: Switch[];
  allStopped: boolean;
  current: (KillEvent & { stopped: number; work: Work[] }) | null;
  log: KillEvent[];
};

export type Status = {
  stopped: string[];
  titles: string[];
  all: boolean;
  by?: string;
};

const count = (work: Work[], state: Work["state"]) =>
  work.filter((w) => w.state === state).length;

/** tally counts what became of the work a stop met. */
export function tally(c: NonNullable<View["current"]>) {
  return {
    stopped: c.stopped,
    stopping: count(c.work, "stopping"),
    finishing: count(c.work, "finishing"),
    unstopped: count(c.work, "unstopped"),
  };
}

/** headline says how far a stop has come. */
export function headline(v: View) {
  if (!v.current) return "";
  const t = tally(v.current);
  if (t.stopping > 0)
    return `Stopping ${t.stopping} Running ${t.stopping === 1 ? "Task" : "Tasks"}…`;
  const left = t.finishing + t.unstopped;
  const what = v.allStopped
    ? "Everything Is Stopped"
    : `${list(v.switches.filter((s) => s.inAll && s.stopped).map((s) => s.title))} Stopped`;
  return left > 0 ? `${what}, Except ${left}` : what;
}

/** list joins names as a sentence does. */
export function list(names: string[]) {
  if (names.length < 2) return names.join("");
  return names.slice(0, -1).join(", ") + " and " + names[names.length - 1];
}

/** eventText says what a log entry did. */
export function eventText(e: Pick<KillEvent, "stop" | "whole" | "titles">) {
  if (e.stop && e.whole) return "Kill All Turned On";
  return `${list(e.titles)} ${e.stop ? "Stopped" : "Turned Back On"}`;
}

/** bannerText is the sentence every page shows while a switch is on. */
export function bannerText(s: Status) {
  const by = s.by ? ` by ${s.by}` : "";
  if (s.all)
    return {
      title: "Kill All is on.",
      body: `${list(s.titles)} are stopped${by}.`,
    };
  const many = s.titles.length > 1;
  return {
    title: `${list(s.titles)} ${many || s.titles[0]?.endsWith("s") ? "are" : "is"} stopped${by}.`,
    body: "Nothing new starts until an administrator turns it back on.",
  };
}
