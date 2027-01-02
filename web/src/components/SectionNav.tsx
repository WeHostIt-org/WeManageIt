// The parts of one thing as a grouped list beside its content, for a page
// with more parts than a row of tabs can hold (a device's page).
import type { ReactNode } from "react";
import "./section-nav.css";

export type Section = {
  id: string;
  label: string;
  badge?: number;
  show: () => ReactNode;
};
export type SectionGroup = { label: string; sections: Section[] };

export function SectionNav({
  label,
  groups,
  active,
  onChange,
}: {
  label: string;
  groups: SectionGroup[];
  active: string;
  onChange: (id: string) => void;
}) {
  const shown = groups.filter((g) => g.sections.length);
  const all = shown.flatMap((g) => g.sections);
  const now = all.find((s) => s.id === active) ?? all[0];
  return (
    <div className="section-nav-box">
      <div className="section-nav">
        <nav className="panel" aria-label={label}>
          {shown.map((g) => (
            <div key={g.label} role="group" aria-label={g.label}>
              <h2 aria-hidden="true">{g.label}</h2>
              {g.sections.map((s) => (
                <button
                  key={s.id}
                  type="button"
                  aria-current={s.id === now.id ? "page" : undefined}
                  onClick={() => onChange(s.id)}
                >
                  {s.label}
                  {!!s.badge && (
                    <span className="section-nav-badge">{s.badge}</span>
                  )}
                </button>
              ))}
            </div>
          ))}
        </nav>
        <section className="section-nav-content" aria-label={now.label}>
          {now.show()}
        </section>
      </div>
    </div>
  );
}
