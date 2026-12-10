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
  useState,
  useSyncExternalStore,
} from "react";
import { Star } from "lucide-react";
import { message } from "../lib/api";
import {
  addPage,
  removeEntry,
  starLabel,
  starMessage,
  starredEntry,
  starrable,
  useQuickAccess,
} from "../lib/quickaccess";
import { offeredPages } from "../lib/sections";
import type { Page } from "../lib/workspaces";

// The page whose title gets the star, and the stars drawn, first first.
type Slot = { page: Page | null; owners: string[] };
let slot: Slot = { page: null, owners: [] };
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

/** PageStar draws the open page's star, once per page. */
export function PageStar() {
  const id = useId();
  const current = useSyncExternalStore(
    subscribe,
    () => slot,
    () => slot,
  );
  useLayoutEffect(() => {
    if (!slot.owners.includes(id)) update({ owners: [...slot.owners, id] });
    return () => update({ owners: slot.owners.filter((x) => x !== id) });
  }, [id]);
  if (!current.page || current.owners[0] !== id) return null;
  return <StarButton page={current.page} />;
}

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

/** StarView draws the star: the shape says the state (filled or outline),
 * never the colour alone, and a status line announces each change. A
 * failure (the limit reached, say) shows beside it. */
export function StarView({
  page,
  starred,
  busy = false,
  said = "",
  error = "",
  onToggle,
}: {
  page: Page;
  starred: boolean;
  busy?: boolean;
  said?: string;
  error?: string;
  onToggle: () => void;
}) {
  const label = starLabel(page, starred);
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
          size={20}
          aria-hidden="true"
          fill={starred ? "currentColor" : "none"}
          strokeWidth={starred ? 1.5 : 2}
        />
      </button>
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
