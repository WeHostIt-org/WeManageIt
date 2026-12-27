import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { inBackground } from "../../lib/loading";
import { inboxPath, type Inbox } from "../notify/myModel";
import { isoDate, type MyWork } from "./model";
import { needsOf, type Asked, type Need } from "./needs";

type State = {
  needs: Need[];
  work: MyWork | null;
  /** error is why the person's issues could not be read. */
  error: string;
  /** partial: the approvals or the mentions could not be read. */
  partial: boolean;
};

let state: State = { needs: [], work: null, error: "", partial: false };
let loading: Promise<void> | null = null;
const changed = new Set<(s: State) => void>();

// The approvals and mentions last read, kept when one cannot be read now.
let asked: Asked[] = [];
let inbox: Inbox["items"] = [];

function load(approvals: boolean) {
  return (loading ??= inBackground(() =>
    Promise.allSettled([
      api<MyWork>("/work/my-work"),
      approvals ? api<Asked[]>("/approvals") : Promise.resolve([]),
      api<Inbox>(inboxPath("unread", { level: "", type: "" }, 100)),
    ]),
  )
    .then(([w, a, n]) => {
      const work = w.status === "fulfilled" ? w.value : state.work;
      if (a.status === "fulfilled") asked = a.value ?? [];
      if (n.status === "fulfilled") inbox = n.value.items ?? [];
      state = {
        work,
        needs: needsOf(asked, inbox, work?.assigned ?? [], isoDate(new Date())),
        error: w.status === "rejected" ? message(w.reason) : "",
        partial: a.status === "rejected" || n.status === "rejected",
      };
      changed.forEach((f) => f(state));
    })
    .finally(() => {
      loading = null;
    }));
}

/** useWorkNeeds is what waits for the person, and their issues, live.
 * approvals says whether they can open Approvals at all. */
export function useWorkNeeds(approvals: boolean) {
  const [now, setNow] = useState(state);
  useEffect(() => {
    changed.add(setNow);
    void load(approvals);
    return () => {
      changed.delete(setNow);
    };
  }, [approvals]);
  const reload = () => load(approvals);
  useLive(["api:/work/issues", "api:/approvals", "api:/notifications"], reload);
  return { ...now, reload };
}
