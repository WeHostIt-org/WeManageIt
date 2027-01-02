// Appears In: where an installed plugin's page is listed besides
// Integrations, which lists every plugin. The plugin may suggest an area
// (manifest area, plugin API 9); an administrator chooses another or
// Integrations only (PUT /api/plugins/{id}/area).
import { useEffect, useId, useState, type FormEvent } from "react";
import { Check } from "lucide-react";
import { api } from "../../lib/api";
import { Panel, Status } from "../../components/workspace";
import {
  areaById,
  areaIds,
  areaTitle,
  ownArea,
  workspaceAreas,
} from "../../lib/workspaces";
import { Failure } from "./parts";
import type { Installed } from "./types";
import { HelpTip } from "../../components/HelpTip";

const integrations = areaIds.Integrations;

export default function AppearsIn({
  plugin,
  onSaved,
}: {
  plugin: Installed;
  onSaved: (p: Installed) => void;
}) {
  const id = useId(),
    suggested = plugin.suggestedArea || integrations;
  const [value, setValue] = useState(plugin.area || integrations),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [saved, setSaved] = useState(false);
  useEffect(() => {
    setValue(plugin.area || integrations);
    setSaved(false);
  }, [plugin.id, plugin.area]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      const p = await api<Installed>(
        `/plugins/${encodeURIComponent(plugin.id)}/area`,
        "PUT",
        { area: value },
      );
      setSaved(true);
      onSaved(p);
      // The sidebar lists plugins from /plugins; have it read them again.
      window.dispatchEvent(new Event("wmi-plugins-changed"));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  const own = plugin.manifest.ownArea?.title;
  const label = (area: (typeof workspaceAreas)[number]) =>
    areaTitle(area) +
    (areaIds[area] === suggested ? " (Suggested by Plugin)" : "");
  return (
    <Panel title="Appears In" className="plugin-setup">
      <form onSubmit={save}>
        <HelpTip doc="marketplace" className="plugin-setup-intro">
          Integrations lists every plugin. Choose another workspace area whose
          sidebar also lists{" "}
          {plugin.manifest.page?.title ?? plugin.manifest.name} under Plugins
          {own ? ", or give it a workspace area of its own" : ""}.
        </HelpTip>
        <div className="field">
          <label htmlFor={id}>Appears In</label>
          <select
            id={id}
            aria-describedby={id + "-hint"}
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
              setSaved(false);
            }}
          >
            {own && (
              <option value={ownArea}>
                {`${own}, an Area of Its Own (Suggested by Plugin)`}
              </option>
            )}
            {workspaceAreas
              .filter((a) => a !== "Integrations")
              .map((a) => (
                <option key={a} value={areaIds[a]}>
                  {label(a)}
                </option>
              ))}
            <option value={integrations}>
              Integrations Only
              {suggested === integrations ? " (Suggested by Plugin)" : ""}
            </option>
          </select>
          <small id={id + "-hint"}>
            {plugin.areaChosen
              ? `An administrator chose this. The plugin suggests ${suggested === integrations ? "Integrations only" : suggested === ownArea ? "an area of its own" : areaTitle(areaById(suggested))}.`
              : "Following the plugin's suggestion, also after it updates."}
          </small>
        </div>
        {error !== null && <Failure error={error} />}
        {saved && <Status tone="good">Saved.</Status>}
        <div className="plugin-setup-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || value === (plugin.area || integrations)}
          >
            <Check size={16} aria-hidden="true" />
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Panel>
  );
}
