// HelpTip is every explanation a page can do without (docs/ACCESSIBILITY.md,
// Help). With Help on, its text shows in place, as it always has. With Help
// off the text is hidden and a small "?" stands beside the item it
// explains: activating it opens a pop-up with the same text and, at the
// bottom, a link to the guide for that item (lib/help-docs).
//
// One pop-up is open at a time. Escape, a click outside or Tab past its
// link closes it; Escape returns focus to the "?". The text element keeps
// its id, so an aria-describedby that points at it works in both modes.
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type HTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
  type SyntheticEvent,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { BookOpen, CircleHelp } from "lucide-react";
import { helpGuides, helpLink } from "../lib/help-docs";

// The open pop-up, shared by every HelpTip so opening one closes another.
let openTip: string | null = null;
const listeners = new Set<() => void>();
export const helpTips = {
  current: () => openTip,
  open(id: string) {
    openTip = id;
    listeners.forEach((l) => l());
  },
  close(id?: string) {
    if (id !== undefined && openTip !== id) return;
    openTip = null;
    listeners.forEach((l) => l());
  },
  subscribe(l: () => void) {
    listeners.add(l);
    return () => void listeners.delete(l);
  },
};

// Where the "?" goes, beside the item the text explains:
// - in the heading or legend just before the text (a section's help);
// - after a label, button or link that holds the text, so the control's
//   name stays its own and a button never sits inside another;
// - else straight after the text (a sentence's or a field's help).
export type Placement = "append" | "after";
const headingSel = "h1, h2, h3, h4, h5, h6, legend";
const holderSel =
  "label, button, a[href], summary, [role=button], [role=option], [role=tab], [role=menuitem], [role=radio], [role=checkbox], [role=switch]";
export function placeFor(text: HTMLElement): {
  at: HTMLElement;
  how: Placement;
} {
  const holder = text.parentElement?.closest<HTMLElement>(holderSel);
  if (holder) return { at: holder, how: "after" };
  // A text that is all its paragraph holds (an empty state's) counts as
  // the paragraph.
  let el: HTMLElement = text;
  while (
    el.parentElement?.matches("p, div") &&
    !el.previousSibling?.textContent?.trim() &&
    !el.nextSibling?.textContent?.trim() &&
    el.parentElement.childElementCount === 1
  )
    el = el.parentElement;
  const prev = el.previousElementSibling;
  if (prev instanceof HTMLElement && prev.matches(headingSel))
    return { at: prev, how: "append" };
  return { at: text, how: "after" };
}

// textOf is an element's own text, without help texts and "?" buttons.
function textOf(el: Element) {
  const copy = el.cloneNode(true) as Element;
  copy
    .querySelectorAll(".help-text, .help-tip, .a11y-hidden")
    .forEach((n) => n.remove());
  return (copy.textContent ?? "").replace(/\s+/g, " ").trim();
}
const short = (s: string) => (s.length > 60 ? s.slice(0, 57) + "…" : s);

// itemLabel names what a help text explains: the heading or label it sits
// beside, else the nearest heading before it.
export function itemLabel(text: HTMLElement, at: HTMLElement): string {
  if (at !== text) {
    const own = textOf(at);
    if (own) return short(own);
  }
  for (let el: Element | null = text; el && el !== document.body;) {
    for (let p = el.previousElementSibling; p; p = p.previousElementSibling) {
      if (p.matches(headingSel + ", label")) {
        const t = textOf(p);
        if (t) return short(t);
      }
      const inner = p.querySelectorAll(headingSel);
      for (let i = inner.length - 1; i >= 0; i--) {
        const t = textOf(inner[i]);
        if (t) return short(t);
      }
    }
    el = el.parentElement;
  }
  return "This Page";
}

// popupPlace puts the pop-up beside the "?": to the right when there is
// room (it then covers nothing below the label), else above, else below;
// always inside the viewport, 8px from its edges.
export function popupPlace(
  btn: { left: number; right: number; top: number; bottom: number },
  pop: { width: number; height: number },
  view: { width: number; height: number },
): { left: number; top: number } {
  const m = 8,
    gap = 6;
  const clampX = (x: number) =>
    Math.max(m, Math.min(x, view.width - pop.width - m));
  const clampY = (y: number) =>
    Math.max(m, Math.min(y, view.height - pop.height - m));
  if (btn.right + gap + pop.width <= view.width - m)
    return { left: btn.right + gap, top: clampY(btn.top - 4) };
  if (btn.top - gap - pop.height >= m)
    return { left: clampX(btn.left), top: btn.top - gap - pop.height };
  return { left: clampX(btn.left), top: clampY(btn.bottom + gap) };
}

// popupKey decides what a key does in an open pop-up: close it (Escape),
// hand focus back to the "?" (Shift+Tab from its start, which the browser
// then keeps), or let Tab past the link move on from the "?" and close.
export function popupKey(
  key: string,
  shift: boolean,
  atStart: boolean,
  atEnd: boolean,
): "close" | "back" | "leave" | null {
  if (key === "Escape") return "close";
  if (key !== "Tab") return null;
  if (shift && atStart) return "back";
  if (!shift && atEnd) return "leave";
  return null;
}

type Tag = "p" | "span" | "small" | "div";
export function HelpTip({
  as: As = "p",
  className,
  children,
  doc,
  section,
  label,
  anchor,
  keep = false,
  ...rest
}: {
  as?: Tag;
  // doc is the help topic (lib/help-docs helpTopics); without it the link
  // goes to the open page's guide. section is a heading in that guide.
  doc?: string;
  section?: string;
  // label names the item, when the heading or label beside it does not.
  label?: string;
  // anchor is where the "?" goes, when not beside the text (Field).
  anchor?: RefObject<HTMLElement | null>;
  // keep shows the text whatever Help is set to, with no "?": for a text
  // that is help only some of the time (a warning or data otherwise).
  keep?: boolean;
  children: ReactNode;
} & HTMLAttributes<HTMLElement>) {
  const id = useId();
  const text = useRef<HTMLElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const [host, setHost] = useState<HTMLElement | null>(null);
  const [name, setName] = useState("");
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const open =
    useSyncExternalStore(helpTips.subscribe, helpTips.current, () => null) ===
    id;
  // The "?" lives in a span of its own, placed beside the item.
  useLayoutEffect(() => {
    const el = text.current;
    if (!el || keep) {
      setHost(null);
      return;
    }
    const span = document.createElement("span");
    span.className = "help-tip";
    const place = anchor?.current
      ? { at: anchor.current, how: "append" as const }
      : placeFor(el);
    if (place.how === "append") place.at.append(span);
    else place.at.after(span);
    setName(label ?? itemLabel(el, place.at));
    setHost(span);
    return () => {
      span.remove();
      helpTips.close(id);
    };
  }, [anchor, label, id, keep]);
  // A heading whose text changes is drawn again without the span: put it
  // back where it was.
  useLayoutEffect(() => {
    const el = text.current;
    if (!host || !el || host.isConnected) return;
    const place = anchor?.current
      ? { at: anchor.current, how: "append" as const }
      : placeFor(el);
    if (place.how === "append") place.at.append(host);
    else place.at.after(host);
  });
  // While open: place the pop-up, follow scrolling, close on a click
  // outside. Opening moves focus into it, so it is read out.
  useLayoutEffect(() => {
    if (!open) {
      setPos(null);
      return;
    }
    const place = () => {
      const b = button.current?.getBoundingClientRect();
      const p = pop.current;
      if (!b || !p) return;
      setPos(
        popupPlace(
          b,
          { width: p.offsetWidth, height: p.offsetHeight },
          {
            width: document.documentElement.clientWidth,
            height: window.innerHeight,
          },
        ),
      );
    };
    place();
    const outside = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!pop.current?.contains(t) && !button.current?.contains(t))
        helpTips.close(id);
    };
    document.addEventListener("pointerdown", outside);
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, id]);
  // Focus goes in once it is placed (hidden until then, it cannot take it).
  const placed = !!pos;
  useLayoutEffect(() => {
    if (open && placed) pop.current?.focus();
  }, [open, placed]);
  // Help turned on shows the text in place: an open pop-up goes.
  useEffect(() => {
    if (!open) return;
    const root = document.documentElement;
    const watch = new MutationObserver(() => {
      if (root.dataset.help === "on") helpTips.close(id);
    });
    watch.observe(root, { attributes: true, attributeFilter: ["data-help"] });
    return () => watch.disconnect();
  }, [open, id]);
  const onKey = (e: KeyboardEvent) => {
    const items = pop.current?.querySelectorAll<HTMLElement>("a[href]");
    const last = items?.[items.length - 1];
    const act = popupKey(
      e.key,
      e.shiftKey,
      document.activeElement === pop.current,
      document.activeElement === last || !last,
    );
    e.stopPropagation();
    if (act === "close") {
      e.preventDefault();
      helpTips.close(id);
      button.current?.focus();
    } else if (act === "back") {
      e.preventDefault();
      helpTips.close(id);
      button.current?.focus();
    } else if (act === "leave") {
      // Focus goes to the "?" first, so Tab carries on from there.
      button.current?.focus();
      helpTips.close(id);
    }
  };
  // The "?" and its pop-up sit inside other things in React's tree (a
  // card, a row, a button's label): their clicks and presses stay theirs.
  const stop = {
    onPointerDown: (e: SyntheticEvent) => e.stopPropagation(),
    onMouseDown: (e: SyntheticEvent) => e.stopPropagation(),
  };
  const popId = id + "-pop",
    titleId = id + "-title";
  const tip = host
    ? createPortal(
        <>
          <button
            ref={button}
            type="button"
            className="help-tip-button"
            aria-label={"Help: " + name}
            aria-expanded={open}
            aria-controls={open ? popId : undefined}
            onClick={(e) => {
              e.stopPropagation();
              if (open) helpTips.close(id);
              else helpTips.open(id);
            }}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === "Escape" && open) helpTips.close(id);
            }}
            {...stop}
          >
            <CircleHelp size={16} aria-hidden="true" />
          </button>
          {open &&
            createPortal(
              <div
                ref={pop}
                id={popId}
                className="help-tip-pop"
                role="dialog"
                aria-labelledby={titleId}
                tabIndex={-1}
                onKeyDown={onKey}
                onClick={(e) => e.stopPropagation()}
                {...stop}
                style={
                  (pos
                    ? { left: pos.left, top: pos.top }
                    : { visibility: "hidden" }) as CSSProperties
                }
              >
                <strong id={titleId} className="help-tip-title">
                  {name}
                </strong>
                <div className="help-tip-body">{children}</div>
                {helpGuides() && (
                  <a
                    className="help-tip-guide"
                    href={helpLink(doc, section)}
                    onClick={() => helpTips.close(id)}
                  >
                    <BookOpen size={16} aria-hidden="true" />
                    Open The Guide
                  </a>
                )}
              </div>,
              document.body,
            )}
        </>,
        host,
      )
    : null;
  return (
    <>
      <As
        {...rest}
        ref={text as RefObject<never>}
        className={
          keep ? className : className ? "help-text " + className : "help-text"
        }
      >
        {children}
      </As>
      {tip}
    </>
  );
}
