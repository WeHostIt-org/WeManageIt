// TabMenu is the More button at the end of a row of tabs that does not fit
// (TabStrip in workspace.tsx). Its menu lists the tabs that are out of view,
// under their group's name where the row has groups; choosing one selects
// the tab and moves the focus to it, in view. Arrow keys, Home and End move,
// Escape and Tab close.
import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react";
import { ChevronDown } from "lucide-react";

export type TabEntry = {
  label: string;
  group: string;
  disabled: boolean;
  choose: () => void;
};

/** groupTabs puts entries under their group, keeping both orders. */
export function groupTabs<T extends { group: string }>(entries: T[]) {
  const groups: { name: string; tabs: T[] }[] = [];
  for (const e of entries) {
    const last = groups.find((g) => g.name === e.group);
    if (last) last.tabs.push(e);
    else groups.push({ name: e.group, tabs: [e] });
  }
  return groups;
}

/** outOfView says whether a tab is cut off, even in part, by its row. */
export function outOfView(
  tab: { left: number; right: number },
  row: { left: number; right: number },
) {
  return tab.left < row.left - 1 || tab.right > row.right + 1;
}

function hiddenTabs(list: HTMLElement): TabEntry[] {
  const row = list.getBoundingClientRect();
  return Array.from(list.querySelectorAll<HTMLButtonElement>('[role="tab"]'))
    .filter((t) => outOfView(t.getBoundingClientRect(), row))
    .map((t) => ({
      // The badge is a count beside the name, so keep them apart.
      label: Array.from(t.childNodes, (n) => n.textContent?.trim() ?? "")
        .filter(Boolean)
        .join(" "),
      group: t.dataset.group ?? "",
      disabled: t.disabled,
      choose: () => {
        t.click();
        t.focus();
        t.scrollIntoView({ block: "nearest", inline: "nearest" });
      },
    }));
}

type Open = { top: number; right: number; up: boolean; tabs: TabEntry[] };

export default function TabMenu({
  list,
}: {
  list: RefObject<HTMLElement | null>;
}) {
  const [menu, setMenu] = useState<Open | null>(null);
  const ref = useRef<HTMLDivElement>(null),
    trigger = useRef<HTMLButtonElement>(null);
  const open = () => {
    const r = trigger.current?.getBoundingClientRect(),
      row = list.current?.querySelector<HTMLElement>('[role="tablist"]');
    if (!r || !row) return;
    const up = r.bottom > window.innerHeight * 0.6;
    setMenu({
      top: up ? r.top - 6 : r.bottom + 6,
      right: window.innerWidth - r.right,
      up,
      tabs: hiddenTabs(row),
    });
  };
  useEffect(() => {
    if (!menu) return;
    const outside = (e: Event) => {
      if (!ref.current?.contains(e.target as Node)) setMenu(null);
    };
    const resized = () => setMenu(null);
    document.addEventListener("pointerdown", outside);
    window.addEventListener("scroll", outside, true);
    window.addEventListener("resize", resized);
    ref.current
      ?.querySelector<HTMLElement>('[role="menuitem"]')
      ?.focus({ preventScroll: true });
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("scroll", outside, true);
      window.removeEventListener("resize", resized);
    };
  }, [menu]);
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
    if (e.key === "Tab") return close();
    const items = Array.from(
      e.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]'),
    );
    const i = items.indexOf(document.activeElement as HTMLElement);
    const to = {
      ArrowDown: (i + 1) % items.length,
      ArrowUp: (i <= 0 ? items.length : i) - 1,
      Home: 0,
      End: items.length - 1,
    }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    items[to]?.focus();
  }
  return (
    <div className="tab-more" ref={ref}>
      <button
        type="button"
        ref={trigger}
        aria-haspopup="menu"
        aria-expanded={menu !== null}
        aria-label="More Tabs"
        onClick={() => (menu ? setMenu(null) : open())}
        onKeyDown={(e) => {
          if (e.key !== "ArrowDown" || menu) return;
          e.preventDefault();
          open();
        }}
      >
        More
        <ChevronDown size={16} aria-hidden="true" />
      </button>
      {menu && (
        <ul
          className="action-menu-list"
          role="menu"
          aria-label="More Tabs"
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
          <TabMenuItems
            tabs={menu.tabs}
            onChoose={(t) => {
              setMenu(null);
              t.choose();
            }}
          />
        </ul>
      )}
    </div>
  );
}

export function TabMenuItems({
  tabs,
  onChoose,
}: {
  tabs: TabEntry[];
  onChoose: (t: TabEntry) => void;
}) {
  return (
    <>
      {groupTabs(tabs).map((g) => (
        <li key={g.name} role="group" aria-label={g.name || undefined}>
          {g.name && (
            <span className="tab-more-group" aria-hidden="true">
              {g.name}
            </span>
          )}
          {g.tabs.map((t) => (
            <button
              key={t.label}
              type="button"
              role="menuitem"
              tabIndex={-1}
              disabled={t.disabled}
              onClick={() => onChoose(t)}
            >
              {t.label}
            </button>
          ))}
        </li>
      ))}
    </>
  );
}
