// What is set for incident rooms on the Posts tab, and a likeness of a room
// (docs/CHATOPS.md, Incident Rooms).
import { useState } from "react";
import { Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ChatPreview, useApp } from "./ChatPreview";
import type { NamedChannel } from "./panel";
import { partNames, severityNames, type PostSpec } from "./posts";

/** ownRooms are the platforms where the bot can make channels. */
const ownRooms = ["discord", "slack"];

export function RoomPanels({
  post: p,
  provider,
  onChange,
}: {
  post: PostSpec;
  /** provider is the chosen channel's platform, or "" while none is. */
  provider: string;
  onChange: (x: Partial<PostSpec>) => void;
}) {
  const can = !provider || ownRooms.includes(provider);
  return (
    <>
      <Panel title="Room">
        <fieldset className="chatops-checks chatops-how">
          <legend>Each Incident Gets</legend>
          <div className="segmented">
            <button
              type="button"
              aria-pressed={!p.own}
              onClick={() => onChange({ own: false })}
            >
              A Thread
            </button>
            <button
              type="button"
              aria-pressed={p.own}
              disabled={!can && !p.own}
              onClick={() => onChange({ own: true })}
            >
              Its Own Channel
            </button>
          </div>
          <p className="muted chatops-note">
            {p.own
              ? "The bot needs the right to manage channels. A Discord channel copies who may see the channel above, and a Slack one is private when that channel is."
              : can
                ? "The channel shows one message, and the updates go under it. Channels of their own work on Discord and Slack."
                : "The channel shows one message, and the updates go under it. This platform's bots cannot make channels."}
          </p>
        </fieldset>
        <Field label="Open a Room For">
          <select
            value={p.severity}
            onChange={(e) => onChange({ severity: Number(e.target.value) })}
          >
            {severityNames.map(([n, label]) => (
              <option key={n} value={n}>
                {label}
              </option>
            ))}
          </select>
        </Field>
      </Panel>
      <Panel title="What It Posts">
        <fieldset className="chatops-checks chatops-picks">
          <legend>While It Is Open</legend>
          {partNames.room.map(([id, label]) => (
            <label className="check" key={id}>
              <input
                type="checkbox"
                checked={p.parts.includes(id)}
                onChange={(e) =>
                  onChange({
                    parts: partNames.room
                      .map(([x]) => x)
                      .filter((x) =>
                        x === id ? e.target.checked : p.parts.includes(x),
                      ),
                  })
                }
              />
              <span>{label}</span>
            </label>
          ))}
        </fieldset>
        <fieldset className="chatops-checks">
          <legend>When It Is Resolved</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={p.summary}
              onChange={(e) => onChange({ summary: e.target.checked })}
            />
            <span>Post a Summary</span>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={p.close}
              onChange={(e) => onChange({ close: e.target.checked })}
            />
            <span>Close the Room After That</span>
          </label>
        </fieldset>
        <p className="notice warning chatops-note" role="note">
          Everyone in the {p.own ? "room" : "channel"} sees this, also people
          without an account here. It shows what you may see, and stops if you
          lose access.
        </p>
      </Panel>
    </>
  );
}

/** RoomPreview draws a made-up incident, as no room is opened to look at. */
export function RoomPreview({
  post: p,
  channel,
}: {
  post: PostSpec;
  channel?: NamedChannel;
}) {
  const [over, setOver] = useState(false);
  const { app, light, pick } = useApp();
  const has = (part: string) => p.parts.includes(part);
  const updates = [
    has("status") && "Acknowledged by alex.",
    has("people") && "Paged alex.",
    has("alerts") && "Alert added: Disk space is low",
    has("notes") && "alex: Old logs are being removed.",
    over && has("status") && "Resolved by alex: Old logs removed.",
  ].filter((x) => x !== false);
  return (
    <Panel title="Preview" action={pick}>
      <div className="segmented" role="group" aria-label="State">
        {(
          [
            [false, "While It Is Open"],
            [true, "When It Is Resolved"],
          ] as const
        ).map(([v, label]) => (
          <button
            key={label}
            type="button"
            aria-pressed={over === v}
            onClick={() => setOver(v)}
          >
            {label}
          </button>
        ))}
      </div>
      <p className="muted chatops-note">
        {p.own
          ? "In the new channel inc-42-the-shop-is-down"
          : `In ${channel?.name || "the channel"}, with the rest in its thread`}
      </p>
      <ChatPreview
        app={app}
        light={light}
        message={{
          title: "INC-42: The shop is down",
          lines: ["shop.example.com does not answer."],
          color: over ? "green" : "red",
          fields: [
            ["Severity", "Critical"],
            ["State", over ? "Resolved" : "Acknowledged"],
            ["People", "alex"],
          ],
          buttons: over
            ? [{ label: "Open Incident" }]
            : [
                { label: "Mitigated" },
                { label: "Resolve" },
                { label: "Open Incident" },
              ],
        }}
      />
      {updates.map((line) => (
        <ChatPreview
          key={line}
          app={app}
          light={light}
          message={{ title: "", lines: [line] }}
        />
      ))}
      {over && p.summary && (
        <ChatPreview
          app={app}
          light={light}
          message={{
            title: "Summary of INC-42",
            lines: [
              "13:12 Opened",
              "13:14 Acknowledged by alex.",
              "13:41 alex: Old logs are being removed.",
              "13:58 Resolved by alex: Old logs removed.",
            ],
            color: "green",
            fields: [
              ["Lasted", "46 minutes"],
              ["Acknowledged After", "2 minutes"],
              ["People", "alex"],
            ],
            buttons: [{ label: "Open Incident" }],
          }}
        />
      )}
      {over && p.close && (
        <p className="muted chatops-note">Then the room closes.</p>
      )}
      <p className="muted chatops-note">
        A made-up incident. In the room, the incident command needs no number,
        such as /wmi incident note and what you found.
      </p>
    </Panel>
  );
}
