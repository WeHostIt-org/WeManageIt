// What a section of Project Settings applies to, and whether its form holds
// unsaved changes.
import { SettingScope } from "../../components/SettingsSection";
import type { Project } from "./model";

export function ProjectScope({
  project,
  changed,
}: {
  project: Project;
  changed?: boolean;
}) {
  return (
    <SettingScope
      scope="workspace"
      detail={"in " + project.name}
      changed={changed}
    />
  );
}

// Lists are choices here: their order says nothing.
const plain = (v: unknown): unknown => {
  if (Array.isArray(v))
    return v
      .map(plain)
      .sort((a, b) => (JSON.stringify(a) < JSON.stringify(b) ? -1 : 1));
  if (v && typeof v === "object")
    return Object.fromEntries(
      Object.keys(v)
        .sort()
        .map((k) => [k, plain((v as Record<string, unknown>)[k])]),
    );
  return v;
};

/** edited is whether a form differs from what was saved, whatever the order
 * its choices were made in. */
export const edited = (form: unknown, saved: unknown) =>
  JSON.stringify(plain(form)) !== JSON.stringify(plain(saved));
