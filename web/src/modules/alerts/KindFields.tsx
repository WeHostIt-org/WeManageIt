import { useState } from "react";
import { useCached } from "../../lib/pagecache";
import type { ChatOverview } from "../chatops/model";
import { Field } from "../../components/ui";
import { Facts } from "../../components/workspace";

export type KindField = {
  key: string;
  label: string;
  type:
    | "text"
    | "url"
    | "secret"
    | "textarea"
    | "select"
    | "number"
    | "bool"
    // A channel of a ChatOps connection (docs/CHATOPS.md).
    | "chat-channel";
  required?: boolean;
  options?: string[];
  hint?: string;
  placeholder?: string;
  default?: string;
  multiline?: boolean;
  // egress marks the one host a plugin's provider may reach.
  egress?: boolean;
};

export type Kind = {
  name: string;
  label: string;
  group: string;
  fields: KindField[];
  docs?: string;
  builtin?: boolean;
  preset?: boolean;
  // Plugin providers (plugin API 8): the plugin's name and version, and
  // the message format Notifications renders for them.
  plugin?: string;
  pluginVersion?: string;
  format?: string;
};

const formatNames: Record<string, string> = {
  text: "Plain Text",
  markdown: "Markdown",
  html: "HTML",
  slack: "Slack",
  discord: "Discord",
  webhook: "Webhook JSON",
};

export const kindGroups: [string, string][] = [
  ["chat", "Chat"],
  ["incident", "Incident response"],
  ["push", "Push"],
  ["sms", "SMS"],
  ["email", "Email"],
  ["automation", "Automation"],
  ["other", "Other"],
];

// KindSelect picks a destination kind, grouped, with a filter when the
// list is long. The current kind always stays in the list.
export function KindSelect({
  kinds,
  value,
  onChange,
}: {
  kinds: Kind[];
  value: string;
  onChange: (kind: string) => void;
}) {
  const [filter, setFilter] = useState("");
  const q = filter.trim().toLowerCase();
  const shown = kinds.filter(
    (k) =>
      k.name === value ||
      !q ||
      k.label.toLowerCase().includes(q) ||
      k.name.includes(q),
  );
  const known = new Set(kindGroups.map(([g]) => g));
  return (
    <>
      {kinds.length > 12 && (
        <input
          type="search"
          aria-label="Filter destinations"
          placeholder="Filter destinations…"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      )}
      <select
        aria-label="Destination"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        {kindGroups.map(([group, label]) => {
          const list = shown.filter(
            (k) =>
              k.group === group || (group === "other" && !known.has(k.group)),
          );
          return (
            list.length > 0 && (
              <optgroup key={group} label={label}>
                {list.map((k) => (
                  <option key={k.name} value={k.name}>
                    {k.label}
                    {k.plugin ? " · Plugin" : ""}
                  </option>
                ))}
              </optgroup>
            )
          );
        })}
      </select>
    </>
  );
}

/** ChatChannelSelect picks a channel listed in a ChatOps connection. The
 * props Field adds (id, aria-*) go to the select. */
function ChatChannelSelect({
  value,
  onChange,
  ...rest
}: {
  value: string;
  required?: boolean;
  onChange: (channel: string) => void;
}) {
  const read = useCached<ChatOverview>("/chatops");
  const list = read.data?.connections ?? [];
  const known = list.some((c) => c.channels.some((x) => x.id === value));
  return (
    <select {...rest} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">
        {read.data && !list.some((c) => c.channels.length)
          ? "Add a ChatOps connection first"
          : "Choose…"}
      </option>
      {value && read.data && !known && (
        <option value={value}>Removed channel</option>
      )}
      {list
        .filter((c) => c.channels.length > 0)
        .map((c) => (
          <optgroup key={c.id} label={c.name}>
            {c.channels.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </optgroup>
        ))}
    </select>
  );
}

// KindFields renders a registered kind's settings into destination.fields.
// Secret settings are write-only: a saved one is listed in configured as
// fields.<key>, and leaving it empty keeps it.
export function KindFields({
  kind,
  values,
  configured,
  onChange,
}: {
  kind: Kind;
  values: Record<string, string>;
  configured: string[];
  onChange: (values: Record<string, string>) => void;
}) {
  const set = (key: string, v: string) => onChange({ ...values, [key]: v });
  const wide = (f: KindField) => f.type === "textarea" || !!f.multiline;
  const render = (f: KindField) => {
    const stored =
      f.type === "secret" && configured.includes("fields." + f.key);
    let hint = stored
      ? "Stored; leave empty to keep it" + (f.hint ? ". " + f.hint : "")
      : f.hint || (f.required ? undefined : "Optional");
    if (f.egress)
      hint = [f.hint, "The plugin sends here and can reach no other host."]
        .filter(Boolean)
        .join(" ");
    const v = values[f.key] ?? "";
    let input;
    switch (f.multiline ? "textarea" : f.type) {
      case "textarea":
        input = (
          <textarea
            rows={4}
            value={v}
            spellCheck={false}
            placeholder={stored ? "Stored" : f.placeholder}
            onChange={(e) => set(f.key, e.target.value)}
          />
        );
        break;
      case "select":
        input = (
          <select
            value={v || f.default || f.options?.[0] || ""}
            onChange={(e) => set(f.key, e.target.value)}
          >
            {(f.options ?? []).map((o) => (
              <option key={o} value={o}>
                {o}
              </option>
            ))}
          </select>
        );
        break;
      case "chat-channel":
        input = (
          <ChatChannelSelect
            value={v}
            required={f.required}
            onChange={(x) => set(f.key, x)}
          />
        );
        break;
      case "bool":
        return (
          <label className="check" key={f.key}>
            <input
              type="checkbox"
              checked={(v || f.default) === "true"}
              onChange={(e) => set(f.key, e.target.checked ? "true" : "false")}
            />
            {f.label}
            {f.hint && <small> {f.hint}</small>}
          </label>
        );
      default:
        input = (
          <input
            type={
              f.type === "secret"
                ? "password"
                : f.type === "url"
                  ? "url"
                  : f.type === "number"
                    ? "number"
                    : "text"
            }
            min={f.type === "number" ? 0 : undefined}
            autoComplete={f.type === "secret" ? "off" : undefined}
            value={v}
            placeholder={
              stored ? "Stored" : f.placeholder || f.default || undefined
            }
            required={f.required && !stored && !f.default}
            onChange={(e) => set(f.key, e.target.value)}
          />
        );
    }
    return (
      <Field helpDoc="alerts" key={f.key} label={f.label} hint={hint}>
        {input}
      </Field>
    );
  };
  return (
    <>
      {kind.plugin && (
        <p>
          <span className="kind-tag">
            Plugin · {kind.plugin} {kind.pluginVersion ?? ""}
          </span>
        </p>
      )}
      {kind.docs && (
        <p className="muted">
          <a href={kind.docs} target="_blank" rel="noreferrer noopener">
            How to set this up
          </a>
        </p>
      )}
      <div className="form-grid">
        {kind.fields.filter((f) => !wide(f)).map(render)}
      </div>
      {kind.fields.filter(wide).map(render)}
      {kind.plugin && (
        <Facts
          items={[
            [
              "Message Format",
              formatNames[kind.format ?? ""] ?? kind.format ?? "Plain Text",
            ],
            [
              "Sent By",
              `The ${kind.plugin} plugin, in WeManageIt's plugin sandbox`,
            ],
          ]}
        />
      )}
    </>
  );
}
