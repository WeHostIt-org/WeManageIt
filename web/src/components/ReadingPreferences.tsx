import { useEffect, useState } from "react";
import {
  appearance,
  resolved,
  saveAppearance,
  defaultAppearance,
  textSizes,
  type Appearance,
} from "../lib/theme";
import { HelpTip } from "./HelpTip";

export default function ReadingPreferences() {
  const [look, setLook] = useState(appearance);
  useEffect(() => {
    const update = () => setLook(appearance());
    window.addEventListener("wmi-appearance", update);
    return () => window.removeEventListener("wmi-appearance", update);
  }, []);
  const choose = (patch: Partial<Appearance>) =>
    saveAppearance({ ...look, ...patch });
  return (
    <section
      className="panel reading-preferences"
      aria-labelledby="reading-title"
    >
      <h2 id="reading-title">Appearance &amp; Reading</h2>
      <HelpTip doc="help" className="muted">
        Saved in this browser. Accessibility in your account menu opens this
        page; in the classic header it is a button with the same settings.
      </HelpTip>
      <div className="reading-columns">
        <div>
          <fieldset className="segmented">
            <legend>Text preset</legend>
            {(
              [
                [14, "Compact"],
                [16, "Comfortable"],
                [18, "Larger"],
              ] as const
            ).map(([size, label]) => (
              <label key={size}>
                <input
                  type="radio"
                  name="text-preset"
                  checked={look.textSize === size}
                  onChange={() => choose({ textSize: size })}
                />
                {label}
              </label>
            ))}
          </fieldset>
          <div className="text-size-label">
            <label htmlFor="reading-size">Text size</label>
            <output htmlFor="reading-size">
              {Math.round((look.textSize / 16) * 100)}%
            </output>
          </div>
          <input
            id="reading-size"
            type="range"
            min="0"
            max="7"
            step="1"
            value={textSizes.indexOf(look.textSize)}
            aria-valuetext={`${Math.round((look.textSize / 16) * 100)} percent`}
            aria-describedby="reading-size-help"
            onChange={(e) =>
              choose({ textSize: textSizes[Number(e.target.value)] })
            }
          />
          <HelpTip doc="help" id="reading-size-help" className="muted small">
            Eight steps, from 88% to 175%. Comfortable is 100%. Use the arrow
            keys to adjust.
          </HelpTip>
          <fieldset className="segmented" aria-describedby="density-help">
            <legend>Spacing</legend>
            {(
              [
                ["compact", "Compact"],
                ["comfortable", "Comfortable"],
                ["roomy", "Roomy"],
              ] as const
            ).map(([density, label]) => (
              <label key={density}>
                <input
                  type="radio"
                  name="density"
                  checked={look.density === density}
                  onChange={() => choose({ density })}
                />
                {label}
              </label>
            ))}
          </fieldset>
          <HelpTip doc="help" id="density-help" className="muted small">
            Compact fits more on screen. Roomy puts more space between settings
            and headings.
          </HelpTip>
          <fieldset className="segmented">
            <legend>Theme</legend>
            {(["system", "light", "dark"] as const).map((theme) => (
              <label key={theme}>
                <input
                  type="radio"
                  name="theme"
                  checked={look.theme === theme}
                  onChange={() => choose({ theme })}
                />
                {theme === "system"
                  ? "Device"
                  : theme === "light"
                    ? "Light"
                    : "Dark"}
              </label>
            ))}
          </fieldset>
          <fieldset className="segmented">
            <legend>Contrast</legend>
            {(
              [
                ["system", "Device"],
                ["standard", "Standard"],
                ["more", "High"],
              ] as const
            ).map(([contrast, label]) => (
              <label key={contrast}>
                <input
                  type="radio"
                  name="contrast"
                  checked={look.contrast === contrast}
                  onChange={() => choose({ contrast })}
                />
                {label}
              </label>
            ))}
          </fieldset>
        </div>
        <div className="reading-options">
          <label className="check">
            <input
              type="checkbox"
              checked={look.readingSpacing}
              onChange={(e) => choose({ readingSpacing: e.target.checked })}
              aria-describedby="reading-spacing-help"
            />
            Extra reading space
          </label>
          <HelpTip doc="help" id="reading-spacing-help" className="muted small">
            More space between lines, letters, and words. Code and terminal
            alignment stays intact.
          </HelpTip>
          <label className="check">
            <input
              type="checkbox"
              checked={look.underlineLinks}
              onChange={(e) => choose({ underlineLinks: e.target.checked })}
              aria-describedby="underline-links-help"
            />
            Underline text links
          </label>
          <HelpTip doc="help" id="underline-links-help" className="muted small">
            Recognize links without relying on colour.
          </HelpTip>
          <label className="check">
            <input
              type="checkbox"
              checked={look.clickOutside}
              onChange={(e) => choose({ clickOutside: e.target.checked })}
              aria-describedby="click-outside-help"
            />
            Close dialogs with a click outside
          </label>
          <HelpTip doc="help" id="click-outside-help" className="muted small">
            A dialog you changed something in asks first. Questions, and keys
            that are shown once, stay open.
          </HelpTip>
          <fieldset className="segmented" aria-describedby="motion-help">
            <legend>Motion</legend>
            {(
              [
                ["minimal", "Minimal"],
                ["balanced", "Balanced"],
                ["full", "Full"],
              ] as const
            ).map(([motion, label]) => (
              <label key={motion}>
                <input
                  type="radio"
                  name="motion"
                  checked={resolved(look).motion === motion}
                  onChange={() => choose({ motion })}
                />
                {label}
              </label>
            ))}
          </fieldset>
          <HelpTip
            doc="help"
            section="Motion"
            id="motion-help"
            className="muted small"
          >
            Minimal is used when your device asks for less motion, until you
            choose otherwise.
          </HelpTip>
          <div
            className="reading-sample"
            role="group"
            aria-label="Reading preview"
          >
            <strong>Preview: production environment</strong>
            <p>
              Review container health, read logs, and manage your
              infrastructure.
            </p>
            <span className="badge">Healthy</span>
            <p className="muted small">Last checked just now · 12 containers</p>
            <code>server-01 / 192.0.2.10</code>
          </div>
        </div>
      </div>
      <button
        type="button"
        onClick={() => saveAppearance({ ...defaultAppearance })}
      >
        Reset Appearance &amp; Reading
      </button>
    </section>
  );
}
