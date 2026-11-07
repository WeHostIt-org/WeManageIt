// The panel worker: runs decode and transformations off the main thread.
import { runPipeline, type PanelJob } from "./pipeline";

type Req = { id: number; job: PanelJob };

self.onmessage = (e: MessageEvent<Req>) => {
  const { id, job } = e.data;
  const result = runPipeline(job);
  (self as unknown as { postMessage: (m: unknown) => void }).postMessage({
    id,
    result,
  });
};
