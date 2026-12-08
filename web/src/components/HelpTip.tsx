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
// - in the heading or legend just before the text (a section's help), or
//   in the legend of the group of options just before it;
// - after a label, button or link that holds the text, so the control's
//   name stays its own and a button never sits inside another;
// - on the line of the label just before the text, or of the label of the
//   field just before it ("beside": the label then takes only the width
//   it needs, accessibility.css);
// - a paragraph of its own with no such item before it: in the nearest
//   heading before it in the same card (sharing that heading's "?" when it
//   has one, "join"), else on the line of the nearest label;
// - else straight after the text (a sentence's or a field's help).
export type Placement = "append" | "after" | "beside" | "join";
export type Place = { at: HTMLElement; how: Placement };
const headingSel = "h1, h2, h3, h4, h5, h6, legend";
const holderSel =
  "label, button, a[href], summary, [role=button], [role=option], [role=tab], [role=menuitem], [role=radio], [role=checkbox], [role=switch]";
const fieldSel = "input:not([type=hidden]), select, textarea";
// A card: the nearest heading before a paragraph is looked for inside the
// nearest card that has a heading.
const cardSel =
  "section, article, aside, dialog, details, li, td, .panel, .card, [role=dialog], [role=group], [role=region], [role=tabpanel]";
export function placeFor(text: HTMLElement): Place {
  const holder = text.parentElement?.closest<HTMLElement>(holderSel);
  if (holder)
    return {
      at: holder,
      how: holder instanceof HTMLLabelElement ? labelPlace(holder) : "after",
    };
  // A text that is all its paragraph or its span holds (an empty state's,
  // a panel's note) counts as that paragraph or span.
  let el: HTMLElement = text;
  while (
    el.parentElement?.matches("p, div, span") &&
    !el.previousSibling?.textContent?.trim() &&
    !el.nextSibling?.textContent?.trim() &&
    el.parentElement.childElementCount === 1
  )
    el = el.parentElement;
  const prev = el.previousElementSibling;
  if (prev instanceof HTMLElement) {
    if (prev.matches(headingSel)) return { at: prev, how: "append" };
    const near = besideOf(prev);
    if (near) return near;
  }
  // Only a paragraph of its own, or a text that is all its container holds,
  // looks further back: a text inside a sentence or a row stays where it is.
  if (el !== text || alone(el)) {
    const back = backTo(el);
    if (back) return back;
  }
  return { at: text, how: "after" };
}

// besideOf is the place a help text gets from the element just before it:
// a group of options' legend, a label, or the label of a field.
function besideOf(prev: Element): Place | null {
  if (prev.matches("fieldset")) {
    const legend = prev.querySelector<HTMLElement>(":scope > legend");
    return legend ? { at: legend, how: "append" } : null;
  }
  if (
    prev instanceof HTMLLabelElement &&
    !prev.parentElement?.closest(holderSel + ", " + headingSel)
  )
    return { at: prev, how: labelPlace(prev) };
  if (prev.matches(fieldSel)) {
    const label = (prev as HTMLInputElement).labels?.[0];
    // Its own label, before it in the same container.
    if (
      label &&
      !label.contains(prev) &&
      label.parentElement === prev.parentElement
    )
      return { at: label, how: labelPlace(label) };
  }
  return null;
}

// labelPlace: beside a label, unless the label is one of a row of options
// or fields (a segmented control), where the "?" goes after it in the row.
function labelPlace(label: HTMLElement): Placement {
  if (!inRow(label)) return "beside";
  for (let n = label.nextElementSibling; n; n = n.nextElementSibling)
    if (n.matches("label, button, " + fieldSel)) return "after";
  return "beside";
}
function inRow(el: HTMLElement) {
  const parent = el.parentElement;
  if (!parent) return false;
  const s = getComputedStyle(parent);
  return s.display.includes("flex") && !s.flexDirection.startsWith("column");
}

// alone: a paragraph of its own on its lines, not one item of a row (a
// flex or grid row), where a "?" after it already sits beside it.
function alone(el: HTMLElement) {
  if (!el.matches("p, div")) return false;
  const parent = el.parentElement;
  if (!parent) return false;
  const s = getComputedStyle(parent);
  if (s.display.includes("grid"))
    return s.gridTemplateColumns.trim().split(/\s+/).length < 2;
  return !inRow(el);
}

// backTo is the nearest heading or label before a paragraph in the same
// card: an element before it that is one, a label at the top level of
// one, or the last heading inside one (not the legends and labels of a
// list of items). A heading that has a "?" already shares it.
function backTo(el: HTMLElement): Place | null {
  let card: Element | null = el.parentElement;
  while (card && card !== document.body) {
    card = card.closest(cardSel + ", main");
    if (
      !card ||
      card.matches("main") ||
      [...card.querySelectorAll(headingSel)].some(
        (h) => h.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING,
      )
    )
      break;
    card = card.parentElement;
  }
  card ??= document.body;
  const heading = (h: HTMLElement): Place => ({
    at: h,
    how: h.querySelector(":scope > .help-tip") ? "join" : "append",
  });
  for (let at: Element | null = el; at && at !== card; at = at.parentElement) {
    for (let p = at.previousElementSibling; p; p = p.previousElementSibling) {
      if (!(p instanceof HTMLElement) || p.matches(".help-tip, .help-text"))
        continue;
      if (p.matches(headingSel)) return heading(p);
      // Another card's heading or labels are not this text's.
      if (p.matches(cardSel)) continue;
      const near = besideOf(p);
      if (near) return near;
      const labels = p.querySelectorAll<HTMLElement>(":scope > label");
      for (let i = labels.length - 1; i >= 0; i--) {
        const l = besideOf(labels[i]);
        if (l) return l;
      }
      const hs = p.querySelectorAll<HTMLElement>("h1, h2, h3, h4, h5, h6");
      if (hs.length) return heading(hs[hs.length - 1]);
    }
    if (at.parentElement === card) break;
  }
  return null;
}

// The help texts that share another's "?" (join), by that "?"'s span: its
// pop-up shows them after its own.
const joined = new WeakMap<HTMLElement, Set<HTMLElement>>();

// put places the "?"'s span. Beside a label, the label is marked so that
// the "?" stands at its end (accessibility.css). A second text for the
// same heading (join) or label shares its "?": the span stays hidden and
// the text goes to that "?"'s pop-up.
function put(place: Place, span: HTMLElement, text: HTMLElement) {
  let owner: Element | null = null;
  if (place.how === "join")
    owner = place.at.querySelector(":scope > .help-tip:not(.help-tip-joined)");
  else if (place.how === "beside") {
    owner = place.at.nextElementSibling;
    if (!owner?.matches(".help-tip-beside:not(.help-tip-joined)")) owner = null;
  }
  if (owner instanceof HTMLElement && owner !== span) {
    const set = joined.get(owner) ?? new Set();
    set.add(text);
    joined.set(owner, set);
    span.classList.remove("help-tip-beside");
    span.classList.add("help-tip-joined");
    span.style.removeProperty("position-anchor");
    owner.after(span);
    return;
  }
  span.classList.toggle("help-tip-beside", place.how === "beside");
  span.classList.remove("help-tip-joined");
  if (place.how === "append" || place.how === "join") place.at.append(span);
  else place.at.after(span);
  if (place.how !== "beside") span.style.removeProperty("position-anchor");
  else {
    const at = place.at;
    if (!at.dataset.helpBeside) {
      const d = getComputedStyle(at).display;
      at.dataset.helpBeside = d.includes("flex")
        ? "flex"
        : d.includes("grid")
          ? "grid"
          : "block";
      at.style.setProperty("anchor-name", "--help-" + ++anchors);
    }
    span.style.setProperty(
      "position-anchor",
      at.style.getPropertyValue("anchor-name"),
    );
  }
}
let anchors = 0;
function unput(span: HTMLElement, text: HTMLElement | null) {
  const label = span.previousElementSibling;
  span.parentElement
    ?.querySelectorAll<HTMLElement>(":scope > .help-tip")
    .forEach((o) => text && joined.get(o)?.delete(text));
  span.remove();
  if (
    span.classList.contains("help-tip-beside") &&
    label instanceof HTMLElement &&
    !label.nextElementSibling?.matches(".help-tip-beside")
  ) {
    delete label.dataset.helpBeside;
    label.style.removeProperty("anchor-name");
  }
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
// always inside the viewport, 8px from its edges, and below view.top (the
// top bar while it is on screen) unless it does not fit otherwise.
export function popupPlace(
  btn: { left: number; right: number; top: number; bottom: number },
  pop: { width: number; height: number },
  view: { width: number; height: number; top?: number },
): { left: number; top: number } {
  const m = 8,
    gap = 6,
    minY = (view.top ?? 0) + m;
  const clampX = (x: number) =>
    Math.max(m, Math.min(x, view.width - pop.width - m));
  const clampY = (y: number) =>
    Math.max(m, Math.min(Math.max(y, minY), view.height - pop.height - m));
  if (btn.right + gap + pop.width <= view.width - m)
    return { left: btn.right + gap, top: clampY(btn.top - 4) };
  if (btn.top - gap - pop.height >= minY)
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
    const place: Place = anchor?.current
      ? { at: anchor.current, how: "append" }
      : placeFor(el);
    put(place, span, el);
    setName(label ?? itemLabel(el, place.at));
    setHost(span);
    return () => {
      unput(span, el);
      helpTips.close(id);
    };
  }, [anchor, label, id, keep]);
  // A heading whose text changes is drawn again without the span: put it
  // back where it was.
  useLayoutEffect(() => {
    const el = text.current;
    if (!host || !el || host.isConnected) return;
    put(
      anchor?.current ? { at: anchor.current, how: "append" } : placeFor(el),
      host,
      el,
    );
  });
  // While open: place the pop-up, follow scrolling, close on a click
  // outside. Opening moves focus into it, so it is read out.
  useLayoutEffect(() => {
    if (!open) {
      setPos(null);
      return;
    }
    // Help texts that share this "?" (join) follow its own.
    const more = pop.current?.querySelector(".help-tip-more");
    if (more && host) {
      more.replaceChildren(
        ...[...(joined.get(host) ?? [])].map((t) => {
          const copy = t.cloneNode(true) as HTMLElement;
          copy.removeAttribute("id");
          copy.querySelectorAll("[id]").forEach((n) => n.removeAttribute("id"));
          copy.querySelectorAll(".help-tip").forEach((n) => n.remove());
          return copy;
        }),
      );
    }
    const place = () => {
      const b = button.current?.getBoundingClientRect();
      const p = pop.current;
      if (!b || !p) return;
      // The top bar, while on screen, is not covered.
      const bar = document.querySelector(".topbar")?.getBoundingClientRect();
      setPos(
        popupPlace(
          b,
          { width: p.offsetWidth, height: p.offsetHeight },
          {
            width: document.documentElement.clientWidth,
            height: window.innerHeight,
            top: bar && bar.bottom > 0 && b.top >= bar.bottom ? bar.bottom : 0,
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
  }, [open, id, host]);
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
                <div className="help-tip-body help-tip-more" />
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
