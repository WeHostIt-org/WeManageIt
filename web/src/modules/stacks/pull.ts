// Pull Images: what the dialog reads from a pull's execution while it runs
// (its progress lines) and from its result once it is done.

export type ImageVersion = { id?: string; digest?: string };

/** One service's image in a finished pull (GET /stacks/{id}/pull). */
export type PulledImage = {
  service: string;
  image: string;
  running: ImageVersion;
  before: ImageVersion;
  after: ImageVersion;
  state:
    | "updated"
    | "current"
    | "built"
    | "pinned"
    | "missing"
    | "skipped"
    | "unknown";
  recreate: boolean;
};

export type PullResult = {
  jobId: string;
  stackId: string;
  services: PulledImage[];
  failed?: string;
  pulledAt: string;
};

/** A service's state while the pull runs, from its progress lines. */
export type PullingImage = { service: string; image: string; state: string };

export const LIVE_LABELS: Record<string, string> = {
  waiting: "Waiting",
  pulling: "Pulling",
  pulled: "Pulled",
  skipped: "Skipped",
  failed: "Failed",
  updated: "Newer image",
  current: "Already latest",
};

export const RESULT_LABELS: Record<PulledImage["state"], string> = {
  updated: "Newer image pulled",
  current: "Already latest",
  built: "Built on the Server",
  pinned: "Pinned by digest",
  missing: "Not on the Server",
  skipped: "Skipped by Compose",
  unknown: "Image unknown",
};

export function tone(state: string) {
  if (state === "failed" || state === "missing") return "bad";
  if (state === "updated" || state === "pulled") return "good";
  if (state === "pulling" || state === "waiting") return "warn";
  return "neutral";
}

/** pulling reads the services' states from an execution's progress. */
export function pulling(progress?: {
  data?: Record<string, unknown>;
}): PullingImage[] {
  const images = progress?.data?.images;
  if (!Array.isArray(images)) return [];
  return images.filter(
    (i): i is PullingImage =>
      !!i &&
      typeof i === "object" &&
      typeof (i as PullingImage).service === "string",
  );
}

/** recreatable lists the services whose containers run an older image than
 * the one their reference now names. */
export function recreatable(result: PullResult | null) {
  return (result?.services ?? [])
    .filter((s) => s.recreate)
    .map((s) => s.service);
}

/** short shows a digest, or an image ID without one, by its first 12
 * characters. */
export function short(v?: ImageVersion) {
  const s = (v?.digest || v?.id || "").replace(/^sha256:/, "");
  return s ? s.slice(0, 12) : "—";
}

/** summary says in a sentence what a pull found. */
export function summary(result: PullResult) {
  const updated = result.services.filter((s) => s.state === "updated").length;
  const recreate = recreatable(result).length;
  const skipped = result.services.filter((s) => s.state === "skipped").length;
  if (result.failed && !updated)
    return "The pull failed before any newer image arrived.";
  if (!updated && !recreate)
    return skipped
      ? `Compose skipped ${skipped === 1 ? "1 image" : skipped + " images"}, so ${skipped === 1 ? "it was" : "they were"} not checked for a newer one.`
      : "Every image is already the latest.";
  const pulled =
    updated === 1
      ? "1 newer image was pulled"
      : `${updated} newer images were pulled`;
  if (!recreate) return pulled + ". Every service already runs it.";
  return `${pulled}. ${recreate === 1 ? "1 service runs" : recreate + " services run"} an older image until recreated.`;
}
