// SettingsSection is one card of a settings page: its title, what the
// settings in it apply to, whether it holds unsaved changes, and its fields
// in one to three columns. SettingScope is the same line on its own, for a
// settings form that brings its own layout.
import { useRef, type ReactNode } from "react";
import { Panel } from "./workspace";
import { scopeLabels, type SettingsScope } from "../lib/settings-catalog";
import "./settings-section.css";

export type { SettingsScope };

// What Core sets on each save is no edit of the reader's.
const plain = (v: unknown) =>
  JSON.stringify(
    v && typeof v === "object" && !Array.isArray(v)
      ? { ...v, version: undefined, updatedAt: undefined, updatedBy: undefined }
      : v,
  );

/** differs is whether two versions of the settings differ in these keys;
 * without keys, in anything but their version. */
export function differs<T extends object>(
  a: T | null | undefined,
  b: T | null | undefined,
  keys?: (keyof T)[],
): boolean {
  if (!a || !b) return false;
  const of = (v: T) => plain(keys ? keys.map((k) => v[k] ?? null) : v);
  return of(a) !== of(b);
}

const versionOf = (v: unknown) =>
  v && typeof v === "object" && "version" in v
    ? (v as { version: unknown }).version
    : undefined;

/** useEdited is whether a form's value differs from what was last saved:
 * saved when the caller has it, else the first value seen, which a new
 * version (saving gives one) replaces. */
export function useEdited(
  value: unknown,
  saved?: unknown,
  version: unknown = versionOf(value),
): boolean {
  const base = useRef<{ text: string; version: unknown } | null>(null);
  if (value === null || value === undefined) return false;
  const text = plain(value);
  if (saved !== undefined) return text !== plain(saved);
  if (!base.current || base.current.version !== version)
    base.current = { text, version };
  return text !== base.current.text;
}

/** ScopeLine says what settings apply to, and marks unsaved changes. */
export function ScopeLine({
  scope,
  detail,
  changed,
}: {
  scope: SettingsScope;
  // detail narrows it, such as "for this cluster".
  detail?: string;
  changed: boolean;
}) {
  return (
    <span className="setting-scope">
      <span className="setting-scope-label">
        Applies to: {scopeLabels[scope]}
        {detail && `, ${detail}`}
      </span>
      <span role="status">
        {changed && (
          <span className="setting-changed">
            <span aria-hidden="true" className="setting-changed-dot" />
            Unsaved changes
          </span>
        )}
      </span>
    </span>
  );
}

/** SettingScope heads a settings form. Give it changed, or the form's
 * value to have it work that out. */
export function SettingScope({
  scope,
  detail,
  changed,
  value,
  saved,
  version,
}: {
  scope: SettingsScope;
  detail?: string;
  changed?: boolean;
  value?: unknown;
  saved?: unknown;
  version?: unknown;
}) {
  const edited = useEdited(value, saved, version ?? versionOf(value));
  return (
    <p className="setting-scope-row">
      <ScopeLine scope={scope} detail={detail} changed={changed ?? edited} />
    </p>
  );
}

export default function SettingsSection({
  title,
  scope,
  detail,
  changed,
  children,
  action,
}: {
  title: string;
  scope: SettingsScope;
  detail?: string;
  changed: boolean;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <Panel title={title} action={action} className="settings-section">
      <SettingScope scope={scope} detail={detail} changed={changed} />
      <div className="form-grid settings-fields">{children}</div>
    </Panel>
  );
}
