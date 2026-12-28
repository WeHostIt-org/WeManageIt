// HiddenByAdministrator stands in the page area when an administrator set
// the page, or its workspace, to Always Hidden for this person
// (lib/sections.ts). It is not a permission: the API still answers.
import { EyeOff } from "lucide-react";
import { HelpTip } from "./HelpTip";

export function HiddenByAdministrator({
  title,
  homeLabel,
  onHome,
}: {
  title: string;
  homeLabel: string;
  onHome: () => void;
}) {
  return (
    <div className="not-included-page">
      <section className="panel not-included" aria-label="Hidden section">
        <h3>
          <EyeOff size={20} aria-hidden="true" />
          Hidden by Your Administrator
        </h3>
        <p className="muted">
          {title} is hidden for you.{" "}
          <HelpTip as="span" doc="settings.sections">
            Ask an administrator if you need it. Hiding changes what the app
            shows, not what you may do.
          </HelpTip>
        </p>
        <div className="button-row">
          <button type="button" className="primary" onClick={onHome}>
            {homeLabel}
          </button>
        </div>
      </section>
    </div>
  );
}
