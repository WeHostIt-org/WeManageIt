// Combobox is a text box with a list of suggestions under it, in place of the
// browser's own <datalist>, whose list cannot be styled, cannot be opened
// upward or matched to the box, and shows differently in every browser. The
// caller finds the options, so they may come from Core or from a list it has.
// Arrow keys, Home and End move, Enter chooses, Escape closes only the list.
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { Check, ChevronDown } from "lucide-react";
import { matchParts, menuPlace, type MenuPlace } from "../lib/combobox";
import "./combobox.css";

export type ComboOption = {
  value: string;
  label: string;
  /** detail is a second, quieter line. */
  detail?: string;
  mark?: ReactNode;
};

export function Combobox({
  id,
  text,
  onText,
  options,
  onPick,
  selected,
  search = text,
  busy = false,
  empty = "No Matches",
  pickFirst = false,
  startOpen = false,
  keepOpen = false,
  placeholder,
  maxLength,
  onKeyDown,
  onBlur,
  "aria-describedby": describedBy,
}: {
  id?: string;
  /** text is what the box holds. */
  text: string;
  onText: (text: string) => void;
  options: ComboOption[];
  onPick: (value: string) => void;
  /** selected is the option chosen now, which gets a tick. */
  selected?: string;
  /** search is the part of the options to embolden. */
  search?: string;
  /** busy says the options are not yet those for the text. */
  busy?: boolean;
  /** empty is what the list says without options; "" shows no list. */
  empty?: string;
  /** pickFirst lets Enter choose the first option of a search. Leave it out
   * where the typed text is itself an answer. */
  pickFirst?: boolean;
  startOpen?: boolean;
  /** keepOpen leaves the list open after a choice, to make another. */
  keepOpen?: boolean;
  placeholder?: string;
  maxLength?: number;
  /** onKeyDown gets the keys the list does not use. */
  onKeyDown?: (e: KeyboardEvent<HTMLInputElement>) => void;
  onBlur?: () => void;
  "aria-describedby"?: string;
}) {
  const listId = useId();
  const input = useRef<HTMLInputElement>(null),
    pop = useRef<HTMLDivElement>(null),
    list = useRef<HTMLUListElement>(null);
  const [open, setOpen] = useState(startOpen);
  // moved is the option the arrow keys are on; -1 before they are used.
  const [moved, setMoved] = useState(-1);
  const [waiting, setWaiting] = useState(false);
  const [place, setPlace] = useState<MenuPlace | null>(null);
  const shown = open && (options.length > 0 || busy || empty !== "");
  const active =
    moved >= 0
      ? Math.min(moved, options.length - 1)
      : pickFirst && search && options.length
        ? 0
        : -1;

  useLayoutEffect(() => {
    if (!shown) return;
    // In the top layer, above a dialog and outside every box that clips
    // (browsers without popovers keep it fixed in the page).
    const p = pop.current;
    if (p?.showPopover && !p.matches(":popover-open")) p.showPopover();
    const put = () => {
      const box = input.current?.getBoundingClientRect();
      if (box)
        setPlace(
          menuPlace(box, {
            width: document.documentElement.clientWidth,
            height: window.innerHeight,
          }),
        );
    };
    const scrolled = (e: Event) => {
      if (!pop.current?.contains(e.target as Node)) put();
    };
    put();
    window.addEventListener("scroll", scrolled, true);
    window.addEventListener("resize", put);
    // What is chosen may move the box, such as chips wrapping above it.
    const size = new ResizeObserver(put);
    if (input.current) size.observe(input.current);
    return () => {
      window.removeEventListener("scroll", scrolled, true);
      window.removeEventListener("resize", put);
      size.disconnect();
    };
  }, [shown]);
  useLayoutEffect(() => {
    if (shown && active >= 0)
      list.current?.children[active]?.scrollIntoView({ block: "nearest" });
  }, [shown, active]);

  const close = () => {
    setOpen(false);
    setMoved(-1);
    setWaiting(false);
  };
  function pick(i: number) {
    const o = options[i];
    if (!o) return;
    if (keepOpen) setMoved(-1);
    else close();
    onPick(o.value);
  }
  useEffect(() => {
    if (!waiting || busy) return;
    setWaiting(false);
    const want = text.trim().toLowerCase();
    pick(options.findIndex((o) => o.value.toLowerCase() === want));
  }, [waiting, busy]);
  function keys(e: KeyboardEvent<HTMLInputElement>) {
    if (e.nativeEvent.isComposing) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!shown) return setOpen(true);
      const n = options.length;
      if (!n) return;
      const step = e.key === "ArrowDown" ? 1 : -1;
      return setMoved(active < 0 && step < 0 ? n - 1 : (active + step + n) % n);
    }
    if (shown) {
      if (e.key === "Escape") {
        // Only the list closes, not the form or dialog it is in.
        e.preventDefault();
        e.stopPropagation();
        return close();
      }
      if (moved >= 0 && (e.key === "Home" || e.key === "End")) {
        e.preventDefault();
        return setMoved(e.key === "Home" ? 0 : options.length - 1);
      }
      if (e.key === "Enter" && (active >= 0 || pickFirst)) {
        // While the options are still those of an earlier text, Enter waits
        // for them, and then chooses only what was typed in full, never one
        // the person has not seen.
        e.preventDefault();
        if (busy) setWaiting(true);
        else pick(active);
        return;
      }
    }
    onKeyDown?.(e);
  }
  return (
    <div className="combobox">
      <input
        ref={input}
        id={id}
        role="combobox"
        aria-expanded={shown}
        aria-controls={shown ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={
          shown && active >= 0 ? `${listId}-${active}` : undefined
        }
        aria-describedby={describedBy}
        value={text}
        maxLength={maxLength}
        spellCheck={false}
        autoComplete="off"
        placeholder={placeholder}
        onChange={(e) => {
          setMoved(-1);
          setWaiting(false);
          setOpen(true);
          onText(e.target.value);
        }}
        onClick={() => setOpen(true)}
        onKeyDown={keys}
        onBlur={() => {
          close();
          onBlur?.();
        }}
      />
      {/* For the pointer; the keyboard has the arrow keys. */}
      <span
        className="combobox-arrow"
        aria-hidden="true"
        onMouseDown={(e) => {
          e.preventDefault();
          input.current?.focus();
          if (shown) close();
          else setOpen(true);
        }}
      >
        <ChevronDown size={16} />
      </span>
      {shown && (
        <div
          ref={pop}
          popover="manual"
          className="combobox-list"
          style={place ?? { visibility: "hidden" }}
          // The box keeps the focus while the list is used.
          onMouseDown={(e) => e.preventDefault()}
        >
          <ul
            ref={list}
            id={listId}
            role="listbox"
            aria-label="Suggestions"
            aria-busy={busy || undefined}
          >
            {options.map((o, i) => (
              <li
                key={o.value}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={o.value === selected}
                data-active={i === active || undefined}
                onClick={() => pick(i)}
              >
                {o.mark}
                <span className="combobox-text">
                  <span>
                    <Match text={o.label} search={search} />
                  </span>
                  {o.detail && (
                    <small>
                      <Match text={o.detail} search={search} />
                    </small>
                  )}
                </span>
                {o.value === selected && <Check size={16} aria-hidden="true" />}
              </li>
            ))}
          </ul>
          {options.length === 0 && (
            <p role="status">{busy ? "Searching…" : empty}</p>
          )}
        </div>
      )}
    </div>
  );
}

function Match({ text, search }: { text: string; search: string }) {
  const [before, hit, after] = matchParts(text, search);
  return hit ? (
    <>
      {before}
      <b>{hit}</b>
      {after}
    </>
  ) : (
    <>{text}</>
  );
}
