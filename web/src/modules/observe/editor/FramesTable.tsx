// FramesTable shows frames as plain tables: the table view, the
// transformation debug view and the inspector's data tab.
import { useState } from "react";
import type { Frame } from "../lib/frames";

const cell = (v: unknown, type: string) => {
  if (v === null || v === undefined) return "";
  if (type === "time" && typeof v === "number")
    return new Date(v).toISOString();
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
};

export const frameName = (f: Frame, i: number) =>
  f.name ||
  [
    f.refId,
    f.fields.find((x) => x.labels && Object.keys(x.labels).length)?.labels &&
      Object.entries(
        f.fields.find((x) => x.labels && Object.keys(x.labels).length)!.labels!,
      )
        .map(([k, v]) => `${k}=${v}`)
        .join(", "),
  ]
    .filter(Boolean)
    .join(" ") ||
  `Frame ${i + 1}`;

export function FrameTable({
  frame,
  max = 200,
  caption,
}: {
  frame: Frame;
  max?: number;
  caption: string;
}) {
  const n = frame.fields.reduce((m, f) => Math.max(m, f.values.length), 0);
  return (
    <div className="table-scroll oe-frame" tabIndex={0} aria-label={caption}>
      <table>
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            {frame.fields.map((f, i) => (
              <th key={i} scope="col">
                {f.state?.displayName ?? f.name}
                {f.labels && Object.keys(f.labels).length > 0 && (
                  <small className="row-detail">
                    {Object.entries(f.labels)
                      .map(([k, v]) => `${k}=${v}`)
                      .join(", ")}
                  </small>
                )}
                <small className="row-detail">{f.type}</small>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {Array.from({ length: Math.min(n, max) }, (_, r) => (
            <tr key={r}>
              {frame.fields.map((f, i) => (
                <td key={i}>{cell(f.values[r], f.type)}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      {n > max && (
        <p className="dg-note">
          Showing {max.toLocaleString()} of {n.toLocaleString()} rows.
        </p>
      )}
      {n === 0 && <p className="dg-note">No rows.</p>}
    </div>
  );
}

// FramesTable picks one frame of several.
export default function FramesTable({
  frames,
  label,
  max,
}: {
  frames: Frame[];
  label: string;
  max?: number;
}) {
  const [i, setI] = useState(0);
  if (!frames.length) return <p className="dg-note">No data frames.</p>;
  const k = Math.min(i, frames.length - 1);
  return (
    <div className="oe-frames">
      {frames.length > 1 && (
        <label>
          Frame
          <select value={k} onChange={(e) => setI(Number(e.target.value))}>
            {frames.map((f, j) => (
              <option key={j} value={j}>
                {frameName(f, j)} (
                {f.fields.reduce((m, x) => Math.max(m, x.values.length), 0)}{" "}
                rows)
              </option>
            ))}
          </select>
        </label>
      )}
      <FrameTable
        frame={frames[k]}
        caption={`${label}: ${frameName(frames[k], k)}`}
        max={max}
      />
    </div>
  );
}
