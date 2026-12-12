// HeaderMore is the top bar's More menu: the items the bar has no room
// for on a narrow screen (headerFit.ts) are here instead, in the same
// order. It shows only once an item has moved into it (shell.css), and
// each entry only while its item is out of the bar.
import { useEffect, useRef, type ReactNode } from "react";
import { BookOpen, CircleHelp, MoreHorizontal, Plus, Star } from "lucide-react";
import { useAppearance } from "./AccessibilityPanel";
import { wikiHash } from "../lib/wiki";

export default function HeaderMore({
  onAdd,
  tenant,
}: {
  onAdd?: () => void;
  // tenant is the tenant switcher, for the narrowest bars.
  tenant?: ReactNode;
}) {
  const menu = useRef<HTMLDetailsElement>(null);
  const [look, choose] = useAppearance();
  useEffect(() => {
    const dismiss = (e: PointerEvent) => {
      if (menu.current && !menu.current.contains(e.target as Node))
        menu.current.open = false;
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape" && menu.current?.open) {
        menu.current.open = false;
        menu.current.querySelector("summary")?.focus();
      }
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("keydown", escape);
    };
  }, []);
  const close = () => {
    if (menu.current) menu.current.open = false;
  };
  return (
    <details className="header-more" ref={menu}>
      <summary aria-label="More" title="More">
        <MoreHorizontal size={20} aria-hidden="true" />
      </summary>
      <div className="header-more-menu">
        {tenant && <div className="header-more-tenant">{tenant}</div>}
        <button
          type="button"
          data-more="quick-access"
          onClick={() => {
            close();
            // Quick Access opens its own panel from its (hidden) button.
            document.querySelector<HTMLElement>(".qa-button")?.click();
          }}
        >
          <Star size={17} aria-hidden="true" />
          Quick Access
        </button>
        <button
          type="button"
          data-more="help"
          aria-pressed={look.help}
          onClick={() => choose({ help: !look.help })}
        >
          <CircleHelp size={17} aria-hidden="true" />
          Help
          <span className="header-more-state" aria-hidden="true">
            {look.help ? "On" : "Off"}
          </span>
        </button>
        <a data-more="wiki" href={wikiHash()} onClick={close}>
          <BookOpen size={17} aria-hidden="true" />
          Wiki
        </a>
        {onAdd && (
          <button
            type="button"
            data-more="add"
            onClick={() => {
              close();
              onAdd();
            }}
          >
            <Plus size={17} aria-hidden="true" />
            Add Environment
          </button>
        )}
      </div>
    </details>
  );
}
