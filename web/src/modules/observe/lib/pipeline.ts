// The panel data pipeline: decode (Arrow or JSON), transformations, then
// field config. It is pure, so the worker and the synchronous fallback
// (tests, browsers without module workers) run the same code.
import { decodeFrames } from "./arrow";
import { applyFieldConfig, type FieldConfigSource } from "./fieldConfig";
import { normalizeFrames, type Frame } from "./frames";
import {
  applyTransformations,
  type TransformationConfig,
  type TransformContext,
} from "./transformations";

export type PanelJob = {
  // A wmi-frames body, JSON text or parsed JSON frames; or frames already
  // decoded.
  body?: ArrayBuffer | Uint8Array | string | unknown;
  frames?: Frame[];
  transformations?: TransformationConfig[];
  fieldConfig?: FieldConfigSource;
  ctx?: TransformContext;
  // debug keeps every transformation step's output (for the editor).
  debug?: boolean;
};

export type PanelJobResult = {
  frames: Frame[];
  // Frames after transformations, before field config (the editor's
  // table view and the inspector show these).
  raw: Frame[];
  notices: string[];
  steps?: Frame[][];
  error?: string;
};

export function runPipeline(job: PanelJob): PanelJobResult {
  try {
    const input = job.frames
      ? normalizeFrames(job.frames)
      : job.body !== undefined
        ? decodeFrames(job.body)
        : [];
    const t = applyTransformations(
      input,
      job.transformations,
      job.ctx ?? {},
      job.debug,
    );
    const frames = applyFieldConfig(t.frames, job.fieldConfig);
    return { frames, raw: t.frames, notices: t.notices, steps: t.steps };
  } catch (e) {
    return {
      frames: [],
      raw: [],
      notices: [],
      error: (e as Error).message || String(e),
    };
  }
}
