// ChatPreview draws a message as a chat app shows it. It is a likeness for
// the designer: the app itself decides the last details.
import { useState } from "react";
import { Server } from "lucide-react";
import { colorNames } from "./panel";

export type PreviewMessage = {
  title: string;
  lines: string[];
  color?: string;
  fields?: [string, string][];
  compact?: boolean;
  /** chart shows a sample of the picture an alert can carry. */
  chart?: boolean;
  buttons?: { label: string; tone?: "good" | "danger" }[];
};

export type PreviewApp = "discord" | "slack" | "telegram";

export function ChatPreview({
  message: m,
  app = "discord",
  light = false,
  asked,
  only = false,
}: {
  message: PreviewMessage;
  app?: PreviewApp;
  light?: boolean;
  /** asked is the line above an answer, such as "Alex used /deploy". */
  asked?: string;
  /** only marks a message that just one person sees. */
  only?: boolean;
}) {
  const color = colorNames.find(([id]) => id === m.color)?.[2];
  const fields = m.fields ?? [];
  const panel = !!color || fields.length > 0;
  return (
    <div
      className="chat-likeness"
      data-app={app}
      data-light={light || undefined}
    >
      {asked && app !== "telegram" && <p className="chat-asked">{asked}</p>}
      <span className="chat-avatar" aria-hidden="true">
        <Server size={20} />
      </span>
      <div className="chat-body">
        <p className="chat-name">
          WeManageIt {app !== "telegram" && <span>APP</span>}
        </p>
        <div
          className="chat-box"
          data-panel={panel || undefined}
          style={
            color && app !== "telegram" ? { borderLeftColor: color } : undefined
          }
        >
          {m.title && <strong>{m.title}</strong>}
          {m.lines
            .filter((l) => l !== "")
            .map((l, i) => (
              <p key={i}>{l}</p>
            ))}
          {fields.length > 0 &&
            (m.compact || app === "telegram" ? (
              <p>
                {m.compact
                  ? fields.map(([, v]) => v).join(" · ")
                  : fields.map(([k, v]) => (
                      <span key={k} className="chat-line">
                        {k}: {v}
                      </span>
                    ))}
              </p>
            ) : (
              <dl>
                {fields.map(([k, v]) => (
                  <div key={k}>
                    <dt>{k}</dt>
                    <dd>{v}</dd>
                  </div>
                ))}
              </dl>
            ))}
          {m.chart && <SampleChart />}
        </div>
        {!!m.buttons?.length && (
          <div className="chat-buttons">
            {m.buttons.map((b, i) => (
              <span key={i} data-tone={b.tone}>
                {b.label}
              </span>
            ))}
          </div>
        )}
        {only && app !== "telegram" && (
          <p className="chat-only">Only you can see this</p>
        )}
      </div>
    </div>
  );
}

function SampleChart() {
  const points = Array.from({ length: 41 }, (_, i) => {
    const x = i / 40;
    return [
      40 + 440 * x,
      150 - 1.1 * (58 + 33 * x * x + 4 * Math.sin(x * 18)),
    ] as const;
  });
  const line = points
    .map(([x, y]) => x.toFixed(1) + "," + y.toFixed(1))
    .join(" ");
  return (
    <svg
      className="chat-chart"
      viewBox="0 0 500 175"
      role="img"
      aria-label="Sample chart: disk use of example-server over 6 hours, 88% now"
    >
      <text x="12" y="22" className="chat-chart-title">
        example-server Disk, Last 6h
      </text>
      <text x="488" y="22" textAnchor="end" className="chat-chart-title">
        88.0%
      </text>
      {[40, 95, 150].map((y) => (
        <path key={y} d={`M40 ${y}H480`} />
      ))}
      <polygon points={`40,150 ${line} 480,150`} />
      <polyline points={line} />
      <text x="40" y="168">
        6 hours ago
      </text>
      <text x="480" y="168" textAnchor="end">
        Now
      </text>
    </svg>
  );
}

/** useApp keeps which app a preview shows, with its buttons. */
export function useApp() {
  const [app, setApp] = useState<PreviewApp>("discord"),
    [light, setLight] = useState(false);
  const pick = (
    <div className="chatops-pick-app">
      <div className="segmented" role="group" aria-label="Preview as">
        {(
          [
            ["discord", "Discord"],
            ["slack", "Slack"],
            ["telegram", "Telegram"],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            aria-pressed={app === id}
            onClick={() => setApp(id)}
          >
            {label}
          </button>
        ))}
      </div>
      {app === "discord" && (
        <button
          type="button"
          className="text-button"
          onClick={() => setLight(!light)}
        >
          {light ? "Show Dark" : "Show Light"}
        </button>
      )}
    </div>
  );
  return { app, light, pick };
}
