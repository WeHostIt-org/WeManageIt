// Placeholder for panel types not built yet (canvas, flame graph, plugin
// panels): says so, gives the reason, and can show the original JSON.
import { useState } from "react";
import { CircleHelp } from "lucide-react";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

export default function PlaceholderPanel(props: PanelProps) {
  const { options = {}, title, frames, height } = props;
  const [show, setShow] = useState(false);
  const reason: string =
    options.reason ??
    (options.originalType
      ? `The "${options.originalType}" panel type is not supported yet.`
      : "This panel type is not supported yet.");
  const original = options.original ?? options.originalJSON;
  const json =
    original === undefined
      ? ""
      : typeof original === "string"
        ? original
        : JSON.stringify(original, null, 2);
  return (
    <PanelFigure
      title={title}
      summary={`${title}: not supported yet. ${reason}`}
      frames={frames}
      className="obs-placeholder"
    >
      <div className="obs-placeholder-body">
        <p className="status-text unknown">
          <CircleHelp size={16} aria-hidden="true" />
          Not supported yet
        </p>
        <p>{reason}</p>
        {json && (
          <>
            <button
              type="button"
              aria-expanded={show}
              onClick={() => setShow((s) => !s)}
            >
              {show ? "Hide Original JSON" : "View Original JSON"}
            </button>
            {show && (
              <pre
                className="obs-placeholder-json"
                style={{ maxHeight: Math.max(80, height - 110) }}
                tabIndex={0}
              >
                {json}
              </pre>
            )}
          </>
        )}
      </div>
    </PanelFigure>
  );
}
