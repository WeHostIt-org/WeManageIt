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
  type ChangeEvent,
  type FocusEvent,
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { Check, ChevronDown } from "lucide-react";
import {
  matching,
  matchParts,
  menuPlace,
  type MenuPlace,
} from "../lib/combobox";
import "./combobox.css";

export type ComboOption = {
  value: string;
  label: string;
  /** detail is a second, quieter line. */
  detail?: string;
  mark?: ReactNode;
};

export function Combobox({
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
  fill = false,
  mark,
  arrow = true,
  onKeyDown,
  onClick,
  onBlur,
  className,
  ...rest
}: Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "value" | "onChange" | "role" | "list" | "type"
> & {
  /** text is what the box holds. */
  text: string;
  onText: (text: string, e: ChangeEvent<HTMLInputElement>) => void;
  options: ComboOption[];
  onPick?: (value: string) => void;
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
  /** fill types a chosen option into the box, so onText hears of it as of
   * anything typed; onPick is not called. */
  fill?: boolean;
  /** mark is shown in the box, before its text. */
  mark?: ReactNode;
  arrow?: boolean;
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

  // The list is drawn outside its label and row, whose clicks, names and
  // styles would otherwise reach into it, but inside the dialog it is in: the
  // page behind a dialog takes no clicks.
  const [host, setHost] = useState<Element | null>(null);
  useLayoutEffect(
    () => setHost(input.current?.closest("dialog") ?? document.body),
    [],
  );
  useLayoutEffect(() => {
    if (!shown || !host) return;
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
  }, [shown, host]);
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
    if (fill && input.current) typeInto(input.current, o.value);
    if (keepOpen) setMoved(-1);
    else close();
    if (!fill) onPick?.(o.value);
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
      {mark && (
        <span className="combobox-mark" aria-hidden="true">
          {mark}
        </span>
      )}
      <input
        autoComplete="off"
        spellCheck={false}
        {...rest}
        ref={input}
        className={className}
        data-marked={mark ? true : undefined}
        role="combobox"
        aria-expanded={shown}
        aria-controls={shown ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={
          shown && active >= 0 ? `${listId}-${active}` : undefined
        }
        value={text}
        onChange={(e) => {
          setMoved(-1);
          setWaiting(false);
          setOpen(true);
          onText(e.target.value, e);
        }}
        onClick={(e) => {
          setOpen(true);
          onClick?.(e);
        }}
        onKeyDown={keys}
        onBlur={(e: FocusEvent<HTMLInputElement>) => {
          close();
          onBlur?.(e);
        }}
      />
      {/* For the pointer; the keyboard has the arrow keys. */}
      {arrow && (
        <span
          className="combobox-arrow"
          aria-hidden="true"
          onMouseDown={(e) => {
            e.preventDefault();
            if (rest.disabled) return;
            input.current?.focus();
            if (shown) close();
            else setOpen(true);
          }}
          // A label around the box would pass the click on to it.
          onClick={(e) => e.preventDefault()}
        >
          <ChevronDown size={16} />
        </span>
      )}
      {shown &&
        host &&
        createPortal(
          <div
            ref={pop}
            popover="manual"
            className="combobox-list"
            style={place ?? { visibility: "hidden" }}
            // The box keeps the focus while the list is used.
            onMouseDown={(e) => {
              e.preventDefault();
              e.stopPropagation();
            }}
            // A press in the list is not one outside the menu the box is in.
            onPointerDown={(e) => e.stopPropagation()}
            onClick={(e) => e.stopPropagation()}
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
                  {o.mark && (
                    <span className="combobox-option-mark" aria-hidden="true">
                      {o.mark}
                    </span>
                  )}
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
                  {o.value === selected && (
                    <Check size={16} aria-hidden="true" />
                  )}
                </li>
              ))}
            </ul>
            {options.length === 0 && (
              <p role="status">{busy ? "Searching…" : empty}</p>
            )}
          </div>,
          host,
        )}
    </div>
  );
}

/** typeInto puts text in a box as if it was typed, so React's onChange runs. */
function typeInto(box: HTMLInputElement, text: string) {
  Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )!.set!.call(box, text);
  box.dispatchEvent(new Event("input", { bubbles: true }));
}

/** SuggestInput is an <input> that suggests values but takes any: what a
 * <datalist> was for. It takes an input's own attributes and onChange. */
export function SuggestInput({
  suggestions,
  separator,
  value,
  onChange,
  ...rest
}: Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "value" | "role" | "list" | "type"
> & {
  value: string;
  /** suggestions may be left out, for a plain box. */
  suggestions?: readonly (string | { value: string; detail?: string })[];
  /** separator splits a box that holds several values; the last one gets the
   * suggestions. */
  separator?: string;
}) {
  if (!suggestions)
    return <input {...rest} value={value} onChange={onChange} />;
  const at = separator ? value.lastIndexOf(separator) + 1 : 0;
  const before = at ? value.slice(0, at) + " " : "";
  const typed = value.slice(at).trim();
  const all = suggestions.map((x) => {
    const o = typeof x === "string" ? { value: x, detail: undefined } : x;
    return { value: before + o.value, label: o.value, detail: o.detail };
  });
  // A whole value is an answer, not a search: the list offers the others.
  const whole = all.some((o) => o.label === typed);
  const search = whole ? "" : typed;
  return (
    <Combobox
      {...rest}
      text={value}
      onText={(_, e) => onChange?.(e)}
      options={matching(all, search).slice(0, 200)}
      selected={whole ? before + typed : undefined}
      search={search}
      empty=""
      arrow={all.length > 0}
      fill
    />
  );
}

/** Choice picks one of a few or many options, as a <select> does, and finds
 * them by typing. What is typed is only a search: leaving puts it back. */
export function Choice({
  value,
  options,
  onChange,
  onFocus,
  onBlur,
  onClick,
  ...rest
}: Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "value" | "onChange" | "role" | "list" | "type"
> & {
  value: string;
  options: ComboOption[];
  onChange: (value: string) => void;
  startOpen?: boolean;
}) {
  const [typed, setTyped] = useState<string | null>(null);
  const now = options.find((o) => o.value === value);
  return (
    <Combobox
      // A short list needs no keyboard on a phone.
      inputMode={options.length <= 8 ? "none" : undefined}
      {...rest}
      text={typed ?? now?.label ?? ""}
      onText={setTyped}
      options={matching(options, typed ?? "")}
      onPick={(picked) => {
        setTyped(null);
        onChange(picked);
      }}
      selected={value}
      search={typed ?? ""}
      mark={typed === null ? now?.mark : undefined}
      pickFirst
      onFocus={(e) => {
        e.currentTarget.select();
        onFocus?.(e);
      }}
      onClick={(e) => {
        if (typed === null) e.currentTarget.select();
        onClick?.(e);
      }}
      onBlur={(e) => {
        setTyped(null);
        onBlur?.(e);
      }}
    />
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
