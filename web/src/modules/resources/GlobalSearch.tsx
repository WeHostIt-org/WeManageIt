// GlobalSearch is the command palette (docs/design/search.md §8.1). The
// header keeps a search box as the click target; Ctrl/Cmd+K, or / when
// not typing, opens a centred dialog with a combobox over grouped results
// (useSearch.tsx).
import { useRef, useState, type RefObject } from "react";
import { Search, X } from "lucide-react";
import type { Destination } from "../../lib/search";
import { useSearchKeys } from "./searchKeys";
import { SearchHints, useSearch, type SearchProps } from "./useSearch";

export type { Destination };

/** SearchTrigger is the header's search box: a button that opens the search. */
export function SearchTrigger({
  onClick,
  trigger,
}: {
  onClick: () => void;
  trigger: RefObject<HTMLButtonElement | null>;
}) {
  return (
    <button
      ref={trigger}
      type="button"
      className="global-search-trigger"
      data-tour="search"
      aria-haspopup="dialog"
      aria-keyshortcuts="Control+K /"
      onClick={onClick}
    >
      <Search size={16} aria-hidden="true" />
      <span>Search…</span>
      <kbd aria-hidden="true">/</kbd>
    </button>
  );
}

export default function GlobalSearch(props: SearchProps) {
  const [open, setOpen] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null),
    trigger = useRef<HTMLButtonElement>(null);
  function close() {
    setOpen(false);
    if (dialog.current?.open) dialog.current.close();
  }
  const search = useSearch({ ...props, open, onClose: close });
  function show() {
    setOpen(true);
    if (!dialog.current?.open) dialog.current?.showModal();
    requestAnimationFrame(() => {
      search.input.current?.focus();
      search.input.current?.select();
    });
  }
  useSearchKeys((query) => {
    if (query !== undefined) search.setQuery(query);
    show();
  });
  return (
    <div className="global-search">
      <SearchTrigger trigger={trigger} onClick={show} />
      <dialog
        ref={dialog}
        className="palette"
        aria-label="Search"
        onCancel={(e) => {
          e.preventDefault();
          if (search.actionsOf) search.leaveActions();
          else close();
        }}
        onClose={() => {
          setOpen(false);
          trigger.current?.focus();
        }}
        onMouseDown={(e) => {
          // A click on the backdrop (the dialog itself, outside its box) closes it.
          if (e.target === dialog.current) close();
        }}
      >
        <div className="palette-box">
          <div className="palette-bar">
            {search.bar}
            <button
              type="button"
              className="icon-button"
              aria-label="Close search"
              onClick={close}
            >
              <X size={18} />
            </button>
          </div>
          {search.results}
          <SearchHints id={search.id} back={!!search.actionsOf} />
        </div>
      </dialog>
      {search.extras}
    </div>
  );
}
