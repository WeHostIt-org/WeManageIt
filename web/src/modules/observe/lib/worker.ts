// Runs the panel pipeline (decode + transformations + field config) in a
// web worker, with a synchronous fallback for tests and for browsers that
// cannot start module workers. apache-arrow is loaded only by the worker
// or the fallback chunk, never by the page's main chunk.
import type { PanelJob, PanelJobResult } from "./pipeline";

export type { PanelJob, PanelJobResult };

type Pending = {
  resolve: (r: PanelJobResult) => void;
  reject: (e: Error) => void;
};

let worker: Worker | null = null;
let broken = false;
let nextId = 1;
const pending = new Map<number, Pending>();

function getWorker(): Worker | null {
  if (broken || typeof Worker === "undefined") return null;
  if (worker) return worker;
  try {
    worker = new Worker(new URL("./panel.worker.ts", import.meta.url), {
      type: "module",
      name: "observe-panels",
    });
    worker.onmessage = (
      e: MessageEvent<{ id: number; result: PanelJobResult }>,
    ) => {
      const p = pending.get(e.data.id);
      if (!p) return;
      pending.delete(e.data.id);
      p.resolve(e.data.result);
    };
    worker.onerror = (e) => {
      // A worker that cannot load (CSP, old browser) switches every job,
      // including the ones in flight, to the fallback.
      e.preventDefault?.();
      broken = true;
      worker?.terminate();
      worker = null;
      const jobs = [...pending.values()];
      pending.clear();
      for (const p of jobs) p.reject(new Error("worker unavailable"));
    };
    return worker;
  } catch {
    broken = true;
    return null;
  }
}

export async function runSync(job: PanelJob): Promise<PanelJobResult> {
  const { runPipeline } = await import("./pipeline");
  return runPipeline(job);
}

// processPanelData runs a job, in the worker when it can. sync forces the
// fallback (tests).
export async function processPanelData(
  job: PanelJob,
  opts: { sync?: boolean } = {},
): Promise<PanelJobResult> {
  const w = opts.sync ? null : getWorker();
  if (!w) return runSync(job);
  const id = nextId++;
  // The body is copied, not transferred, so the fallback can still read it
  // if the worker fails.
  try {
    return await new Promise<PanelJobResult>((resolve, reject) => {
      pending.set(id, { resolve, reject });
      try {
        w.postMessage({ id, job });
      } catch (e) {
        pending.delete(id);
        reject(e as Error);
      }
    });
  } catch {
    return runSync(job);
  }
}
