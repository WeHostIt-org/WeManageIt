// RowMenu is the one overflow menu for a row, card or page header: a button
// that opens a floating list of actions. It is fixed to the viewport so
// scrolling tables never clip it, and opens upward near the bottom. Routine
// actions come first; destructive ones follow in a group of their own, under
// a rule and in the danger colour, whatever order the caller gives them in.
// Arrow keys, Home and End move, Escape and Tab close, and focus is back on
// the menu's button before an action runs, so a dialog the action opens
// returns focus there. Unavailable actions stay focusable (aria-disabled) so
// keyboard and screen reader users still reach the reason.
import {
  Fragment,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentType,
  type KeyboardEvent,
} from "react";
import { MoreHorizontal } from "lucide-react";

export type RowAction = {
  label: string;
  onSelect: () => unknown;
  icon?: ComponentType<{ size?: number; "aria-hidden"?: "true" }>;
  /** danger puts the action in the separate destructive group. */
  danger?: boolean;
  disabled?: boolean;
  /** reason says why a disabled action is unavailable, read out with it. */
  reason?: string;
  /** showReason writes the reason under the action too. */
  showReason?: boolean;
  /** reasonLink is where the reason can be resolved, such as a setting. */
  reasonLink?: string;
};

/** splitActions keeps the given order within routine and destructive. */
export const splitActions = <A extends { danger?: boolean }>(actions: A[]) => ({
  routine: actions.filter((a) => !a.danger),
  danger: actions.filter((a) => a.danger),
});

/** blockActions turns every action off for one reason, such as a Server that
 * cannot be reached. The menu still opens and says why. */
export const blockActions = <A extends RowAction>(
  actions: A[],
  reason: string,
): A[] =>
  reason
    ? actions.map((a) => ({
        ...a,
        disabled: true,
        reason,
        showReason: false,
        reasonLink: undefined,
      }))
    : actions;

/** menuName is the menu button's accessible name. A label may already read
 * as one ("More actions for web"). */
export const menuName = (label: string) =>
  /^(more\s+)?actions for /i.test(label)
    ? label
    : label.replace(/^more for /i, "").length < label.length
      ? "More actions for " + label.slice("More for ".length)
      : "Actions for " + label;

type Place = { top: number; right: number; up: boolean };

export default function RowMenu({
  label,
  actions,
  text,
  name,
}: {
  /** label names what the actions act on. */
  label: string;
  actions: RowAction[];
  /** text shows words beside the icon, such as "More". */
  text?: string;
  /** name replaces "Actions for …" on a menu that offers one kind of
   * choice, such as "Move To: OPS-12"; it starts with the text shown. */
  name?: string;
}) {
  const [menu, setMenu] = useState<Place | null>(null);
  const ref = useRef<HTMLDivElement>(null),
    trigger = useRef<HTMLButtonElement>(null);
  function place() {
    const r = trigger.current?.getBoundingClientRect();
    if (!r) return;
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
    // Follow the button when the page or a table scrolls, but not when the
    // menu's own list does.
    const scrolled = (e: Event) => {
      if (!ref.current?.contains(e.target as Node)) place();
    };
    document.addEventListener("pointerdown", close);
    window.addEventListener("scroll", scrolled, true);
    window.addEventListener("resize", place);
    ref.current
      ?.querySelector<HTMLElement>('[role="menuitem"]')
      ?.focus({ preventScroll: true });
    return () => {
      document.removeEventListener("pointerdown", close);
      window.removeEventListener("scroll", scrolled, true);
      window.removeEventListener("resize", place);
    };
  }, [menu !== null]);
  if (actions.length === 0) return null;
  const called = name ?? menuName(label);
  const close = () => {
    trigger.current?.focus({ preventScroll: true });
    setMenu(null);
  };
  function keys(e: KeyboardEvent<HTMLUListElement>) {
    if (e.key === "Escape") {
      // Only the menu closes, not a dialog it is in.
      e.preventDefault();
      e.stopPropagation();
      return close();
    }
    // Tab moves on from the menu's button.
    if (e.key === "Tab") return close();
    const items = Array.from(
      e.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]'),
    );
    const i = items.indexOf(document.activeElement as HTMLElement);
    const to =
      e.key === "ArrowDown"
        ? (i + 1) % items.length
        : e.key === "ArrowUp"
          ? (i <= 0 ? items.length : i) - 1
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? items.length - 1
              : -1;
    if (to < 0) return;
    e.preventDefault();
    items[to]?.focus();
  }
  return (
    <div className="action-menu" ref={ref}>
      <button
        type="button"
        ref={trigger}
        className={text ? "" : "icon-button"}
        aria-label={called}
        title={text}
        aria-haspopup="menu"
        aria-expanded={menu !== null}
        onClick={() => (menu ? setMenu(null) : place())}
      >
        <MoreHorizontal size={16} aria-hidden="true" />
        {text && <span className="button-label">{text}</span>}
      </button>
      {menu && (
        <ul
          className="action-menu-list"
          role="menu"
          aria-label={called}
          style={{
            right: menu.right,
            // Never past the window's edge; a longer list scrolls.
            maxHeight: (menu.up ? menu.top : window.innerHeight - menu.top) - 8,
            ...(menu.up
              ? { bottom: window.innerHeight - menu.top }
              : { top: menu.top }),
          }}
          onKeyDown={keys}
        >
          <MenuItems actions={actions} close={close} />
        </ul>
      )}
    </div>
  );
}

/** MenuItems is the menu's content: the routine actions, a rule, then the
 * destructive ones. */
export function MenuItems({
  actions,
  close,
}: {
  actions: RowAction[];
  close: () => void;
}) {
  const id = useId();
  const { routine, danger } = splitActions(actions);
  return (
    <>
      {[...routine, ...danger].map((a, i) => {
        const Icon = a.icon;
        const reasonId =
          a.disabled && a.reason ? `${id}-reason-${i}` : undefined;
        return (
          <Fragment key={a.label}>
            {i === routine.length && i > 0 && (
              <li role="separator" className="action-menu-divider" />
            )}
            <li role="none">
              <button
                type="button"
                role="menuitem"
                tabIndex={-1}
                className={a.danger ? "destructive" : ""}
                aria-disabled={a.disabled || undefined}
                aria-describedby={reasonId}
                title={a.disabled ? a.reason : undefined}
                onClick={() => {
                  if (a.disabled) return;
                  close();
                  a.onSelect();
                }}
              >
                {Icon && <Icon size={16} aria-hidden="true" />}
                {a.label}
              </button>
              {/* Beside the button, not in it, so the reason describes the
                  action without becoming part of its name. */}
              {reasonId &&
                (a.showReason ? (
                  <small id={reasonId} className="menu-hint">
                    {a.reasonLink ? (
                      <a
                        role="menuitem"
                        tabIndex={-1}
                        href={a.reasonLink}
                        onClick={close}
                      >
                        {a.reason}
                      </a>
                    ) : (
                      a.reason
                    )}
                  </small>
                ) : (
                  <span id={reasonId} className="a11y-hidden">
                    {a.reason}
                  </span>
                ))}
            </li>
          </Fragment>
        );
      })}
    </>
  );
}
