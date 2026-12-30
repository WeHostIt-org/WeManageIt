// The star beside a workspace page's title (docs/QUICK-ACCESS.md): a toggle
// that adds the page to the person's Quick Access or removes it. App names
// the open page with useStarPage (none while a resource page, the Wiki or
// Page Not Found is in front); the page's title component (SectionTitle,
// ResourceHeader, or a page's own heading) draws PageStar, and only the
// first one drawn shows, so a page with more than one title row still has
// one star.
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type FormEvent,
} from "react";
import { Pin, Star } from "lucide-react";
import { PageGuide } from "./PageGuide";
import { message } from "../lib/api";
import {
  addItem,
  addPage,
  addView,
  itemStarLabel,
  pinnedEntry,
  removeEntry,
  starLabel,
  starMessage,
  starredEntry,
  starrable,
  useQuickAccess,
  type QuickAccessEntry,
  type StarItem,
} from "../lib/quickaccess";
import { pinCandidate, type PinCandidate, type PinNames } from "../lib/pinview";
import { offeredPages } from "../lib/sections";
import type { Page } from "../lib/workspaces";

// The page, or the item on its own page, whose title gets the star, whether
// Pin This View may show (and the open resource's name for its label), and
// the places that can draw them, first first; own marks the heading of a
// resource's own page.
type Slot = {
  page: Page | null;
  item: StarItem | null;
  pin: PinNames | null;
  owners: { id: string; own: boolean }[];
};
let slot: Slot = { page: null, item: null, pin: null, owners: [] };
const listeners = new Set<() => void>();
function update(next: Partial<Slot>) {
  slot = { ...slot, ...next };
  listeners.forEach((l) => l());
}
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
};

/** useStarPage names the page whose title gets the star, or null for
 * none. */
export function useStarPage(page: Page | null) {
  useEffect(() => {
    if (slot.page !== page) update({ page });
  }, [page]);
}

/** useStarItem names the item whose own page is open, or null for none. */
export function useStarItem(item: StarItem | null) {
  const page = item?.page,
    href = item?.href;
  useEffect(() => {
    update({ item: page && href ? { page, href } : null });
  }, [page, href]);
}

/** usePinView lets Pin This View show beside the star (on a page or a
 * resource page) while pinning is possible, with the open resource's
 * name for the suggested label; null hides it. */
export function usePinView(names: PinNames | null) {
  const on = names !== null,
    detailName = names?.detailName;
  useEffect(() => {
    update({ pin: on ? { detailName } : null });
  }, [on, detailName]);
}

/** PageStar draws the open page's star, once per page. title is the open
 * item's name, from its page's heading. */
export function PageStar({ title }: { title?: string }) {
  const id = useId(),
    own = !!title;
  const current = useSyncExternalStore(
    subscribe,
    () => slot,
    () => slot,
  );
  useLayoutEffect(() => {
    update({ owners: [...slot.owners, { id, own }] });
    return () => update({ owners: slot.owners.filter((x) => x.id !== id) });
  }, [id, own]);
  // A resource's page opens over its list, which stays drawn but hidden, so
  // the resource's own heading comes before the list's.
  const drawn =
    (!current.page && current.owners.filter((o) => o.own).pop()) ||
    current.owners[0];
  if (drawn?.id !== id) return null;
  const item = title ? current.item : null;
  return (
    <>
      <PageGuide />
      {current.page && <StarButton page={current.page} />}
      {item && <ItemStar item={item} name={title!} announce />}
      {current.pin && <PinViewButton names={current.pin} starred={item} />}
    </>
  );
}

// The address's fragment, read again when it changes. Pages such as
// Explore rewrite it with history.replaceState, which fires no event, so it
// is also checked once a second while Pin This View is drawn.
function useHash() {
  const [hash, setHash] = useState(() => location.hash);
  useEffect(() => {
    const read = () => setHash(location.hash);
    window.addEventListener("hashchange", read);
    window.addEventListener("popstate", read);
    const timer = setInterval(read, 1000);
    return () => {
      window.removeEventListener("hashchange", read);
      window.removeEventListener("popstate", read);
      clearInterval(timer);
    };
  }, []);
  return hash;
}

// The open page's main heading, for a suggested label.
const heading = () =>
  document.querySelector("main h1")?.textContent?.trim() || undefined;

/** PinViewButton is Pin This View: shown only when the open page keeps a
 * view in its link (lib/pinview.ts). Unpinned, it opens a small form with
 * a suggested label to edit; pinned, it removes the pin. An item's first tab
 * has its star instead (starred). */
export function PinViewButton({
  names,
  starred = null,
}: {
  names: PinNames;
  starred?: StarItem | null;
}) {
  const hash = useHash();
  const list = useQuickAccess();
  const candidate = pinCandidate(hash, names);
  const offered = offeredPages();
  if (!candidate) return null;
  if (starred && (starred.href + "/").startsWith(candidate.href + "/"))
    return null;
  if (offered.length > 0 && !offered.includes(candidate.page)) return null;
  return (
    <PinView
      key={candidate.href}
      candidate={candidate}
      pinned={pinnedEntry(list, candidate.href)}
      suggest={() => pinCandidate(hash, { ...names, heading: heading() })}
    />
  );
}

/** PinView draws the control and its form. */
export function PinView({
  candidate,
  pinned,
  suggest = () => candidate,
  startOpen = false,
}: {
  candidate: PinCandidate;
  pinned?: QuickAccessEntry;
  suggest?: () => PinCandidate | null;
  startOpen?: boolean;
}) {
  const [open, setOpen] = useState(startOpen);
  const [label, setLabel] = useState(candidate.label);
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState(""),
    [error, setError] = useState("");
  const button = useRef<HTMLButtonElement>(null);
  const formId = useId(),
    labelId = useId();
  const name = pinned ? pinLabel(true) : pinLabel(false);
  function close(refocus = true) {
    setOpen(false);
    if (refocus) button.current?.focus();
  }
  async function act(work: () => Promise<void>, done: string) {
    setBusy(true);
    setError("");
    try {
      await work();
      setSaid(done);
      return true;
    } catch (e) {
      setSaid("");
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    const text = label.trim() || candidate.label;
    if (
      await act(
        () => addView(candidate.pageKey, candidate.href, text),
        `Pinned ${text} to Quick Access`,
      )
    )
      close();
  }
  return (
    <span className="page-star-wrap page-pin-wrap">
      <button
        ref={button}
        type="button"
        className={"page-star page-pin" + (pinned ? " starred" : "")}
        aria-pressed={!!pinned}
        aria-label={name}
        title={name}
        aria-expanded={pinned ? undefined : open}
        aria-controls={open ? formId : undefined}
        aria-busy={busy || undefined}
        onClick={() => {
          if (busy) return;
          if (pinned)
            void act(
              () => removeEntry(pinned.id),
              `Removed ${pinned.label || candidate.label} from Quick Access`,
            );
          else {
            setLabel(suggest()?.label ?? candidate.label);
            setError("");
            setOpen(!open);
          }
        }}
      >
        <Pin
          size={18}
          aria-hidden="true"
          fill={pinned ? "currentColor" : "none"}
          strokeWidth={pinned ? 1.5 : 2}
        />
      </button>
      {open && !pinned && (
        <form
          id={formId}
          className="page-pin-form"
          role="dialog"
          aria-label="Pin This View"
          onSubmit={(e) => void submit(e)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              close();
            }
          }}
        >
          <label htmlFor={labelId}>Label</label>
          <input
            id={labelId}
            autoFocus
            value={label}
            maxLength={80}
            onFocus={(e) => e.currentTarget.select()}
            onChange={(e) => setLabel(e.target.value)}
          />
          <p className="help-text">
            Saves this link to Quick Access. It opens this view as it is now.
          </p>
          <div className="page-pin-actions">
            <button type="submit" className="primary" disabled={busy}>
              Pin View
            </button>
            <button type="button" onClick={() => close()}>
              Cancel
            </button>
          </div>
        </form>
      )}
      <span className="sr-only" role="status" aria-live="polite">
        {said}
      </span>
      {error && (
        <span className="page-star-error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}

/** The pin's accessible name: the action it takes. */
export const pinLabel = (pinned: boolean) =>
  pinned ? "Remove This View from Quick Access" : "Pin This View";

/** StarButton is the toggle itself. */
export function StarButton({ page }: { page: Page }) {
  const list = useQuickAccess();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState(""),
    [error, setError] = useState("");
  if (!starrable(page)) return null;
  const offered = offeredPages();
  if (offered.length > 0 && !offered.includes(page)) return null;
  const entry = starredEntry(list, page);
  return (
    <StarView
      page={page}
      starred={!!entry}
      busy={busy}
      said={said}
      error={error}
      onToggle={async () => {
        setBusy(true);
        setError("");
        try {
          if (entry) await removeEntry(entry.id);
          else await addPage(page);
          setSaid(starMessage(page, !entry));
        } catch (e) {
          setSaid("");
          setError(message(e));
        } finally {
          setBusy(false);
        }
      }}
    />
  );
}

/** ItemStar is the star of one item, in its row or on its own page: a Stack,
 * a container, a Server. A list has many, so only the page's own (announce)
 * has a status line; the others say it with aria-pressed. */
export function ItemStar({
  item,
  name,
  announce = false,
}: {
  item: StarItem;
  name: string;
  announce?: boolean;
}) {
  const list = useQuickAccess();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState(""),
    [error, setError] = useState("");
  const offered = offeredPages();
  if (offered.length > 0 && !offered.includes(item.page)) return null;
  const entry = pinnedEntry(list, item.href);
  return (
    <StarToggle
      label={itemStarLabel(name, !!entry)}
      starred={!!entry}
      busy={busy}
      said={announce ? said : undefined}
      error={error}
      size={announce ? 20 : 18}
      onToggle={async () => {
        setBusy(true);
        setError("");
        try {
          if (entry) await removeEntry(entry.id);
          else await addItem(item, name);
          setSaid(
            entry
              ? `Removed ${name} from Quick Access`
              : `Added ${name} to Quick Access`,
          );
        } catch (e) {
          setSaid("");
          setError(message(e));
        } finally {
          setBusy(false);
        }
      }}
    />
  );
}

/** StarView draws the star: the shape says the state (filled or outline),
 * never the colour alone, and a status line announces each change. A
 * failure (the limit reached, say) shows beside it. */
export function StarView({
  page,
  said = "",
  ...rest
}: {
  page: Page;
  starred: boolean;
  busy?: boolean;
  said?: string;
  error?: string;
  onToggle: () => void;
}) {
  return (
    <StarToggle label={starLabel(page, rest.starred)} said={said} {...rest} />
  );
}

function StarToggle({
  label,
  starred,
  busy = false,
  said,
  error = "",
  size = 20,
  onToggle,
}: {
  label: string;
  starred: boolean;
  busy?: boolean;
  said?: string;
  error?: string;
  size?: number;
  onToggle: () => void;
}) {
  return (
    <span className="page-star-wrap">
      <button
        type="button"
        className={"page-star" + (starred ? " starred" : "")}
        aria-pressed={starred}
        aria-label={label}
        title={label}
        aria-busy={busy || undefined}
        // Not disabled while saving, so focus stays on it.
        onClick={() => {
          if (!busy) onToggle();
        }}
      >
        <Star
          size={size}
          aria-hidden="true"
          fill={starred ? "currentColor" : "none"}
          strokeWidth={starred ? 1.5 : 2}
        />
      </button>
      {said !== undefined && (
        <span className="sr-only" role="status" aria-live="polite">
          {said}
        </span>
      )}
      {error && (
        <span className="page-star-error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}
