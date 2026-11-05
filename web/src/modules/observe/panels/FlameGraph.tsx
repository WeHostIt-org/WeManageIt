// Flame graph panel: draws the profiles source's flame graph frame
// (fields level, value, self, label in depth-first order; a diff frame
// adds valueRight and selfRight) with the shared profile viewer.
import { useMemo } from "react";
import { fromFrame, isFlameFrame } from "../profiles/flame";
import ProfileViewer, { type ViewerMode } from "../profiles/Viewer";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

export default function FlameGraphPanel({
  frames,
  title,
  height,
  options,
  timeZone,
}: PanelProps) {
  const data = useMemo(() => {
    const f = frames.find(isFlameFrame);
    return f ? fromFrame(f) : null;
  }, [frames]);
  const mode: ViewerMode =
    options?.view === "flame" || options?.view === "table"
      ? options.view
      : "both";
  return (
    <PanelFigure
      title={title}
      summary={
        data
          ? `${title}: a flame graph of ${data.nodes.length} stack frames.`
          : `${title}: no flame graph in the data.`
      }
      frames={frames}
      timeZone={timeZone}
      hideData
    >
      {data ? (
        <ProfileViewer
          data={data}
          title={title}
          height={Math.max(160, height - 90)}
          mode={mode}
        />
      ) : (
        <p className="obs-empty">
          The data has no flame graph frame (fields level, value, self and
          label).
        </p>
      )}
    </PanelFigure>
  );
}
