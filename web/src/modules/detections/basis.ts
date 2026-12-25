// What the Detections overview's counts rest on, in words.
import { plural, type Basis } from "../../components/ScoreBasis";
import { formatDateTime } from "../../lib/datetime";
import { sourceLabel, type Overview } from "./model";

export function detectionBasis(data: Overview): Basis {
  const on = data.engine.sources.filter((s) => s.available);
  const off = data.engine.sources.filter((s) => !s.available);
  const running = data.rules.enabled + data.rules.tuned;
  return {
    source: on.length
      ? on.map((s) => sourceLabel(s.name)).join(", ")
      : "No source is available",
    counted: `${plural(running, "rule")} running on the Servers you can read, over ${on.length} of ${plural(data.engine.sources.length, "source")}`,
    leftOut: [
      `${plural(data.rules.draft + data.rules.disabled, "draft or disabled rule")}`,
      ...(data.rules.failing
        ? [plural(data.rules.failing, "failing rule")]
        : []),
      ...(off.length
        ? [
            `sources not available: ${off.map((s) => sourceLabel(s.name)).join(", ")}`,
          ]
        : []),
    ].join(", "),
    period: `The last 24 hours, as of ${formatDateTime(data.generatedAt)}`,
    how: `False positives stay in the hits; ${plural(data.falsePositives7d, "was", "were")} marked in the last 7 days.`,
  };
}
