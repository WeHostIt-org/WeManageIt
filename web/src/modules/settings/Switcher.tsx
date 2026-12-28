// SwitcherPreference is how a person changes workspaces: the new full-screen
// switcher, the classic menu in either header, or whatever the instance uses. It is saved to
// their account (docs/WORKSPACE-SWITCHER.md).
import { useState } from "react";
import { PanelsTopLeft } from "lucide-react";
import { message } from "../../lib/api";
import { saveSwitcher, useSectionView } from "../../lib/sections";
import { ErrorBox, Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import {
  switcherChoices,
  switcherNames,
  switcherOf,
} from "../../components/switcher/areas";
import { useSettingsCard } from "./shell";

export function SwitcherPreference() {
  const view = useSectionView();
  const [error, setError] = useState(""),
    [status, setStatus] = useState("");
  useSettingsCard("switcher", ["api:/me/sections"], () => {}, false);
  async function choose(switcher: string) {
    setError("");
    setStatus("");
    try {
      await saveSwitcher(switcher);
      setStatus("Saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel" aria-labelledby="switcher-title">
      <h3 id="switcher-title">
        <PanelsTopLeft size={20} aria-hidden="true" />
        Workspace Switcher
      </h3>
      <HelpTip doc="settings.switcher" className="muted">
        New has the new header, and a switcher with your workspaces, search and
        what needs you. New Header, Classic Menu keeps that header and brings
        back the short workspace menu. Classic brings back both from before.
      </HelpTip>
      <ErrorBox error={error} />
      <Field label="Header and Switcher">
        <select
          value={view.switcher || "default"}
          onChange={(e) => void choose(e.target.value)}
        >
          <option value="default">
            Instance Default (
            {switcherNames[switcherOf({ ...view, switcher: "default" })]})
          </option>
          {switcherChoices.map((c) => (
            <option key={c} value={c}>
              {switcherNames[c]}
            </option>
          ))}
        </select>
      </Field>
      <p className="muted" role="status">
        {status}
      </p>
    </section>
  );
}
