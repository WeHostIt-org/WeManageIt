// RowMenu is a table row's floating action menu: fixed to the viewport so
// scrolling tables never clip it, opening upward near the bottom, with
// arrow-key movement and Escape returning focus to its button. Unavailable
// actions stay focusable (aria-disabled) so keyboard and screen reader users
// still reach the reason.
import { useEffect, useId, useRef, useState } from "react";
import { MoreHorizontal } from "lucide-react";

export type RowAction = {
  label: string;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
  // Why a disabled action is unavailable, read out with it.
  reason?: string;
};

export default function RowMenu({
  label,
  actions,
}: {
  label: string;
  actions: RowAction[];
}) {
  const [menu, setMenu] = useState<{
    top: number;
    right: number;
    up: boolean;
  } | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  const id = useId();
  function place(button: HTMLButtonElement) {
    const r = button.getBoundingClientRect();
    const up = r.bottom > window.innerHeight * 0.6;
    setMenu({
      top: up ? r.top - 6 : r.bottom + 6,
      right: window.innerWidth - r.right,
      up,
    });
  }
  useEffect(() => {
    if (!menu) return;
    const close = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) setMenu(null);
    };
    const away = () => setMenu(null);
    document.addEventListener("pointerdown", close);
    window.addEventListener("scroll", away, true);
    window.addEventListener("resize", away);
    ref.current
      ?.querySelector<HTMLButtonElement>(".action-menu-list button")
      ?.focus({ preventScroll: true });
    return () => {
      document.removeEventListener("pointerdown", close);
      window.removeEventListener("scroll", away, true);
      window.removeEventListener("resize", away);
    };
  }, [menu !== null]);
  if (actions.length === 0) return null;
  return (
    <div className="action-menu" ref={ref}>
      <button
        type="button"
        className="icon-button"
        aria-label={`Actions for ${label}`}
        aria-haspopup="true"
        aria-expanded={menu !== null}
        onClick={(e) => (menu ? setMenu(null) : place(e.currentTarget))}
      >
        <MoreHorizontal size={16} aria-hidden="true" />
      </button>
      {menu && (
        <ul
          className="action-menu-list"
          style={{
            right: menu.right,
            ...(menu.up
              ? { bottom: window.innerHeight - menu.top }
              : { top: menu.top }),
          }}
          onKeyDown={(e) => {
            const items = Array.from(
              e.currentTarget.querySelectorAll<HTMLButtonElement>("button"),
            );
            const i = items.indexOf(
              document.activeElement as HTMLButtonElement,
            );
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              items[
                (i + (e.key === "ArrowDown" ? 1 : -1) + items.length) %
                  items.length
              ]?.focus();
            }
            if (e.key === "Escape") {
              setMenu(null);
              ref.current
                ?.querySelector<HTMLButtonElement>("button[aria-haspopup]")
                ?.focus();
            }
          }}
        >
          {actions.map((a, i) => {
            const reasonId =
              a.disabled && a.reason ? `${id}-reason-${i}` : undefined;
            return (
              <li key={a.label}>
                <button
                  type="button"
                  className={a.danger ? "destructive" : ""}
                  aria-disabled={a.disabled || undefined}
                  aria-describedby={reasonId}
                  title={a.reason}
                  onClick={() => {
                    if (a.disabled) return;
                    setMenu(null);
                    a.onSelect();
                  }}
                >
                  {a.label}
                </button>
                {/* Beside the button, not in it, so the reason describes
                    the action without becoming part of its name. */}
                {reasonId && (
                  <span id={reasonId} className="a11y-hidden">
                    {a.reason}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
