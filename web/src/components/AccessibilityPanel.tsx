import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type RefObject,
} from "react";
import { CircleHelp, PersonStanding, Settings, X } from "lucide-react";
import {
  appearance,
  colourVisions,
  defaultAppearance,
  resolved,
  saveAppearance,
  type Appearance,
} from "../lib/theme";

// useAppearance follows the stored preference and what it resolves to.
export function useAppearance() {
  const [look, setLook] = useState(appearance);
  useEffect(() => {
    const update = () => setLook(appearance());
    window.addEventListener("wmi-appearance", update);
    return () => window.removeEventListener("wmi-appearance", update);
  }, []);
  const choose = (patch: Partial<Appearance>) =>
    saveAppearance({ ...appearance(), ...patch });
  return [look, choose] as const;
}

// HelpButton shows or hides the explanations on every page.
export function HelpButton() {
  const [look, choose] = useAppearance();
  return (
    <button
      type="button"
      className="header-toggle header-help"
      aria-pressed={look.help}
      title={look.help ? "Hide the explanations" : "Show the explanations"}
      onClick={() => choose({ help: !look.help })}
    >
      <CircleHelp size={20} aria-hidden="true" />
      <span>Help</span>
    </button>
  );
}

const visionLabels: Record<Appearance["colourVision"], string> = {
  standard: "Standard: the usual colours",
  protan: "Protan: protanopia, protanomaly",
  deutan: "Deutan: deuteranopia, deuteranomaly",
  tritan: "Tritan: tritanopia, tritanomaly",
  mono: "Monochrome: achromatopsia, monochromacy",
};
const motionHelp = {
  minimal: "No movement: changes are instant or a simple fade.",
  balanced: "Short transitions, still background.",
  full: "All purposeful motion, including moving backgrounds.",
};

function Segmented<T extends string | number>({
  label,
  value,
  options,
  onChange,
  help,
  hideLabel,
}: {
  // hideLabel keeps the label for screen readers where the section's
  // heading already shows it.
  hideLabel?: boolean;
  label: string;
  value: T;
  options: readonly (readonly [T, string])[];
  onChange: (value: T) => void;
  help?: string;
}) {
  const id = useId();
  return (
    <div className="a11y-setting">
      <span id={id} className={hideLabel ? "a11y-hidden" : undefined}>
        {label}
      </span>
      <div
        className="a11y-segmented"
        role="group"
        aria-labelledby={id}
        aria-describedby={help ? id + "-help" : undefined}
      >
        {options.map(([option, text]) => (
          <button
            key={option}
            type="button"
            aria-pressed={value === option}
            onClick={() => onChange(option)}
          >
            {text}
          </button>
        ))}
      </div>
      {help && <p id={id + "-help"}>{help}</p>}
    </div>
  );
}

function Toggle({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  const id = useId();
  return (
    <div className="a11y-toggle">
      <span id={id}>{label}</span>
      <span className="a11y-state" aria-hidden="true">
        {checked ? "On" : "Off"}
      </span>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        aria-labelledby={id}
        onClick={() => onChange(!checked)}
      />
    </div>
  );
}

// gap is what a floating panel leaves to its button and to the window's edge.
const gap = 8;

// AccessibilityPanel is the settings themselves. It stands under the button
// it is in (AccessibilityButton), or floats: over everything, a dialog
// included, and on whichever side of its anchor has more room.
export function AccessibilityPanel({
  anchor,
  toggles,
  floating,
  onClose,
  onMore,
}: {
  anchor: RefObject<HTMLElement | null>;
  // toggles says that the anchor closes the panel itself when clicked.
  toggles?: boolean;
  floating?: boolean;
  // onClose asks to close it; back says the focus belongs on the button.
  onClose: (back: boolean) => void;
  // onMore opens the full account settings, at Appearance & Reading.
  onMore?: () => void;
}) {
  const [place, setPlace] = useState<CSSProperties>();
  const [reset, setReset] = useState(false);
  const [look, choose] = useAppearance();
  const panel = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const visionId = useId();
  const now = resolved(look);
  const shown = useRef(false);
  const closing = useRef(onClose);
  closing.current = onClose;
  // Turning the screen, resizing or larger text moves the button: Close and
  // Reset stay in the window.
  useLayoutEffect(() => {
    const fit = () => {
      const r = anchor.current?.getBoundingClientRect();
      if (!r || !panel.current) return;
      if (!floating) {
        const room = Math.max(240, window.innerHeight - r.bottom - 24);
        setPlace({ "--a11y-room": `${room}px` } as CSSProperties);
        return;
      }
      const above = r.top - 2 * gap,
        below = window.innerHeight - r.bottom - 2 * gap,
        up = above > below;
      // With little room on either side it covers the button instead.
      const room = Math.min(
        Math.max(above, below, 320),
        window.innerHeight - 2 * gap,
      );
      const wide = panel.current.offsetWidth;
      // Its edge lines up with the button's, on the side it has room for.
      const left =
        r.left + wide + gap <= window.innerWidth ? r.left : r.right - wide;
      setPlace({
        "--a11y-room": `${room}px`,
        "--a11y-left": `${Math.max(gap, left)}px`,
        "--a11y-top": up
          ? "auto"
          : `${Math.min(r.bottom + gap, window.innerHeight - gap - room)}px`,
        "--a11y-bottom": up
          ? `${Math.min(window.innerHeight - r.top + gap, window.innerHeight - gap - room)}px`
          : "auto",
      } as CSSProperties);
    };
    // Browsers without popovers keep it fixed in the page.
    if (floating && panel.current?.showPopover && !shown.current) {
      panel.current.showPopover();
      shown.current = true;
    }
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [look, floating]);
  useEffect(() => {
    panel.current?.querySelector<HTMLElement>("button")?.focus();
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        // Only the panel closes, not the dialog it may be over.
        e.preventDefault();
        e.stopPropagation();
        closing.current(true);
      }
      if (e.key !== "Tab" || !panel.current) return;
      // Focus stays in the panel while it is open.
      const items = panel.current.querySelectorAll<HTMLElement>(
        "button, select, a[href]",
      );
      const first = items[0],
        last = items[items.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    const outside = (e: PointerEvent) => {
      const target = e.target as Node;
      if (panel.current?.contains(target)) return;
      if (toggles && anchor.current?.contains(target)) return;
      closing.current(false);
    };
    document.addEventListener("keydown", key, true);
    document.addEventListener("pointerdown", outside);
    return () => {
      document.removeEventListener("keydown", key, true);
      document.removeEventListener("pointerdown", outside);
    };
  }, []);
  const size = look.textSize <= 16 ? 16 : look.textSize <= 18 ? 18 : 20;
  return (
    <div
      ref={panel}
      className={"a11y-panel" + (floating ? " a11y-floating" : "")}
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      popover={floating ? "manual" : undefined}
      style={place}
    >
      <header>
        <h2 id={titleId}>Accessibility</h2>
        <button
          type="button"
          className="icon-button"
          aria-label="Close"
          onClick={() => onClose(true)}
        >
          <X size={20} aria-hidden="true" />
        </button>
      </header>
      <section aria-label="Display">
        <h3>Display</h3>
        <Segmented
          label="Colour Mode"
          value={look.theme}
          options={[
            ["system", "System"],
            ["light", "Light"],
            ["dark", "Dark"],
          ]}
          onChange={(theme) => choose({ theme })}
        />
        <Segmented
          label="Contrast"
          value={look.contrast}
          options={[
            ["system", "System"],
            ["standard", "Standard"],
            ["more", "High"],
          ]}
          onChange={(contrast) => choose({ contrast })}
        />
        <div className="a11y-setting">
          <label htmlFor={visionId}>Colour Vision</label>
          <select
            id={visionId}
            value={look.colourVision}
            onChange={(e) =>
              choose({
                colourVision: e.target.value as Appearance["colourVision"],
              })
            }
          >
            {colourVisions.map((v) => (
              <option key={v} value={v}>
                {visionLabels[v]}
              </option>
            ))}
          </select>
          <ul className="a11y-legend" aria-label="Status shapes">
            <li>
              <i className="shape-on" aria-hidden="true" />
              On
            </li>
            <li>
              <i className="shape-caution" aria-hidden="true" />
              Caution
            </li>
            <li>
              <i className="shape-off" aria-hidden="true" />
              Off or problem
            </li>
          </ul>
        </div>
      </section>
      <section aria-label="Text">
        <h3>Text</h3>
        <Segmented
          label="Size"
          value={size}
          options={[
            [16, "Standard"],
            [18, "Large"],
            [20, "Largest"],
          ]}
          onChange={(textSize) => choose({ textSize })}
        />
        <Toggle
          label="Bolder Text"
          checked={look.bolderText}
          onChange={(bolderText) => choose({ bolderText })}
        />
        <Toggle
          label="Easier-To-Read Font"
          checked={look.easyFont}
          onChange={(easyFont) => choose({ easyFont })}
        />
        <Toggle
          label="Extra Reading Space"
          checked={look.readingSpacing}
          onChange={(readingSpacing) => choose({ readingSpacing })}
        />
        <Toggle
          label="Underline Links"
          checked={look.underlineLinks}
          onChange={(underlineLinks) => choose({ underlineLinks })}
        />
      </section>
      <section aria-label="Spacing">
        <h3>Spacing</h3>
        <Segmented
          label="Spacing"
          hideLabel
          value={look.density}
          options={[
            ["compact", "Compact"],
            ["comfortable", "Comfortable"],
            ["roomy", "Roomy"],
          ]}
          onChange={(density) => choose({ density })}
          help="Compact fits more on screen. Roomy puts more space between settings and headings."
        />
      </section>
      <section aria-label="Motion">
        <h3>Motion</h3>
        <Segmented
          label="Motion"
          hideLabel
          value={now.motion}
          options={[
            ["minimal", "Minimal"],
            ["balanced", "Balanced"],
            ["full", "Full"],
          ]}
          onChange={(motion) => choose({ motion })}
          help={
            motionHelp[now.motion] +
            (look.motion === "auto" && now.motion === "minimal"
              ? " Your device asks for less motion."
              : "")
          }
        />
      </section>
      <section aria-label="Help">
        <h3>Help</h3>
        <Toggle
          label="Show Help Text on Pages"
          checked={look.help}
          onChange={(help) => choose({ help })}
        />
      </section>
      <footer>
        <span role="status">
          {reset ? "Back to the defaults." : "Saved in this browser."}
        </span>
        <button
          type="button"
          onClick={() => {
            saveAppearance({ ...defaultAppearance });
            setReset(true);
          }}
        >
          Reset
        </button>
        {onMore && (
          <button
            type="button"
            className="a11y-more"
            onClick={() => {
              onClose(false);
              onMore();
            }}
          >
            <Settings size={18} aria-hidden="true" />
            Open Account Settings
          </button>
        )}
      </footer>
    </div>
  );
}

// AccessibilityButton opens the accessibility panel from the header.
export function AccessibilityButton({ onMore }: { onMore?: () => void }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  return (
    <div className="a11y-anchor">
      <button
        ref={button}
        type="button"
        className="header-toggle"
        aria-expanded={open}
        aria-haspopup="dialog"
        title="Accessibility settings"
        onClick={() => setOpen(!open)}
      >
        <PersonStanding size={20} aria-hidden="true" />
        <span>Accessibility</span>
      </button>
      {open && (
        <AccessibilityPanel
          anchor={button}
          toggles
          onClose={(back) => {
            setOpen(false);
            if (back) button.current?.focus();
          }}
          onMore={onMore}
        />
      )}
    </div>
  );
}
