import { useState } from "react";
import { Field } from "../../components/ui";
import { Ago, Facts, Panel } from "../../components/workspace";
import { Markdown } from "../actions/ResultView";
import { settingHint, type PluginSetting, type Source } from "./sourcesModel";

// Plugin sources (plugin API 8, the N13 mockups): the settings a plugin's
// kind of source asks for, and a polled source's Setup tab.

export const sourceEgressHint = "The plugin can reach this host and no other.";

// PluginPreset is what the Setup tab needs of a plugin's preset.
export type PluginPreset = {
  name: string;
  pluginName?: string;
  pluginVersion?: string;
  intervalSec?: number;
  settings?: PluginSetting[];
  setup?: string;
};

// pluginTag names the plugin a preset comes from, with its version.
export function pluginTag(p: PluginPreset) {
  return `Plugin · ${p.pluginName ?? ""} ${p.pluginVersion ?? ""}`.trim();
}

// SettingFields edits a plugin's settings. Secret settings in saved are
// set already: left empty, they keep the saved value.
export function SettingFields({
  settings,
  values,
  onChange,
  saved = [],
  disabled = false,
  isNew = false,
}: {
  settings: PluginSetting[];
  values: Record<string, string>;
  onChange: (v: Record<string, string>) => void;
  saved?: string[];
  disabled?: boolean;
  isNew?: boolean;
}) {
  const set = (name: string, v: string) => onChange({ ...values, [name]: v });
  return (
    <>
      {settings.map((s) => {
        const value = values[s.name] ?? "",
          isSaved = saved.includes(s.name);
        let hint = settingHint(s, sourceEgressHint);
        if (s.type === "secret" && isNew)
          hint = [hint, "Sealed when saved; never shown again."]
            .filter(Boolean)
            .join(" ");
        if (s.type === "boolean")
          return (
            <label className="check" key={s.name}>
              <input
                type="checkbox"
                checked={value === "true"}
                disabled={disabled}
                onChange={(e) => set(s.name, String(e.target.checked))}
              />
              {s.label}
            </label>
          );
        return (
          <Field
            key={s.name}
            label={s.label}
            hint={hint || undefined}
            keepHint={s.type === "secret" && isNew}
          >
            {s.type === "select" ? (
              <select
                value={value}
                required={s.required}
                disabled={disabled}
                onChange={(e) => set(s.name, e.target.value)}
              >
                {!s.required && <option value="">None</option>}
                {(s.options ?? []).map((o) => (
                  <option key={o}>{o}</option>
                ))}
              </select>
            ) : s.type === "textarea" ? (
              <textarea
                rows={4}
                value={value}
                required={s.required}
                placeholder={s.placeholder}
                disabled={disabled}
                onChange={(e) => set(s.name, e.target.value)}
              />
            ) : (
              <input
                type={
                  s.type === "secret"
                    ? "password"
                    : s.type === "number"
                      ? "number"
                      : s.type === "url"
                        ? "url"
                        : "text"
                }
                autoComplete={s.type === "secret" ? "off" : undefined}
                value={value}
                required={s.required && !isSaved}
                placeholder={
                  isSaved
                    ? "A key is set · type to replace it"
                    : s.placeholder || (s.required ? "" : "Optional")
                }
                disabled={disabled}
                onChange={(e) => set(s.name, e.target.value)}
              />
            )}
          </Field>
        );
      })}
    </>
  );
}

// initialSettings fills a new source's settings with the plugin's
// defaults.
export function initialSettings(settings: PluginSetting[] = []) {
  const out: Record<string, string> = {};
  for (const s of settings) if (s.default) out[s.name] = s.default;
  return out;
}

// PollSetupTab is a polled source's Setup tab: the plugin's guide, its
// settings and how its checks go.
export function PollSetupTab({
  source,
  preset,
  editable,
  busy,
  onSave,
}: {
  source: Source;
  preset?: PluginPreset;
  editable: boolean;
  busy: boolean;
  onSave: (settings: Record<string, string>) => Promise<boolean>;
}) {
  const [values, setValues] = useState<Record<string, string>>(
      () => source.settings ?? {},
    ),
    plugin = preset?.pluginName ?? "the plugin";
  const dirty =
    JSON.stringify(values) !== JSON.stringify(source.settings ?? {});
  return (
    <div className="notify-side">
      <div className="notify-stack">
        <Panel
          title={`Connect ${preset?.pluginName ?? source.name}`}
          meta={preset?.setup ? "From the plugin" : undefined}
        >
          {preset?.setup ? (
            <div className="notify-markdown">
              <Markdown source={preset.setup} />
            </div>
          ) : (
            <p className="muted">
              {preset
                ? `Fill in the settings below; ${plugin} checks with them on its interval.`
                : "The plugin that provides this source is not installed. Its settings and events are kept, and checks start again when it is installed."}
            </p>
          )}
        </Panel>
        {preset?.settings && preset.settings.length > 0 && (
          <Panel title="Settings">
            <form
              className="notify-form"
              onSubmit={(e) => {
                e.preventDefault();
                void onSave(values).then((ok) => {
                  if (!ok) return;
                  // Typed secrets are saved; the fields go back to empty.
                  const next = { ...values };
                  for (const s of preset.settings ?? [])
                    if (s.type === "secret") delete next[s.name];
                  setValues(next);
                });
              }}
            >
              <SettingFields
                settings={preset.settings}
                values={values}
                onChange={setValues}
                saved={source.secretSettings}
                disabled={!editable}
              />
              {editable && (
                <div>
                  <button className="primary" disabled={busy || !dirty}>
                    Save
                  </button>
                </div>
              )}
            </form>
          </Panel>
        )}
      </div>
      <Panel title="Checks">
        <Facts
          items={[
            [
              "Every",
              preset?.intervalSec ? `${preset.intervalSec} seconds` : "Unknown",
            ],
            [
              "Last Check",
              source.polledAt ? <Ago at={source.polledAt} /> : "Never",
            ],
            [
              "Last Event",
              source.lastEventAt ? <Ago at={source.lastEventAt} /> : "Never",
            ],
            [
              "Last Error",
              source.lastError ? (
                source.lastError
              ) : (
                <span className="muted">None</span>
              ),
            ],
            [
              "Plugin",
              preset?.pluginName
                ? `${preset.pluginName} ${preset.pluginVersion ?? ""}`.trim()
                : "Not installed",
            ],
          ]}
        />
      </Panel>
    </div>
  );
}
