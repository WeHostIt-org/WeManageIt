// The header's Help menu: getting started (the welcome page, tours, the
// setup checklist, What's New) and reference (the documentation, keyboard
// shortcuts, the explanations on pages). A menu in the ARIA sense: arrows,
// Home and End move, Escape closes and returns focus to the button.
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import {
  BookOpen,
  CircleHelp,
  Footprints,
  Hand,
  Keyboard,
  Lightbulb,
  ListChecks,
  Route,
  Sparkles,
} from "lucide-react";
import { useAppearance } from "../../components/AccessibilityPanel";
import { focusTrigger } from "../../components/headerFit";
import { Modal } from "../../components/ui";
import { wikiHash } from "../../lib/wiki";
import { pageHash, pageTitle, type Page } from "../../lib/workspaces";
import { useSteps } from "./Checklist";
import { progressOf } from "./items";
import {
  changeOnboarding,
  openWhatsNew,
  startTour,
  useOnboarding,
} from "./model";
import { minutesText, type Tour } from "./tours";

type Entry = {
  label: string;
  hint?: string;
  icon: ReactNode;
  run: () => void;
  /** Set for an entry that is on or off. */
  checked?: boolean;
};

export default function HelpMenu({
  shown,
  pageTour,
}: {
  shown: (page: Page) => boolean;
  /** The open page's tour, when it has one. */
  pageTour?: Tour;
}) {
  const s = useOnboarding();
  const { finished, total } = progressOf(useSteps(shown));
  const [look, choose] = useAppearance();
  const [open, setOpen] = useState(false),
    [keys, setKeys] = useState(false);
  const button = useRef<HTMLButtonElement>(null),
    menu = useRef<HTMLDivElement>(null);
  const id = useId();
  useEffect(() => {
    if (!open) return;
    menu.current?.querySelector<HTMLElement>("[role^=menuitem]")?.focus();
    const outside = (e: PointerEvent) => {
      const at = e.target as Node;
      if (!menu.current?.contains(at) && !button.current?.contains(at))
        setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);
  const close = () => {
    setOpen(false);
    focusTrigger(button.current);
  };
  const go = (hash: string) => () => {
    location.hash = hash;
  };
  const start: Entry[] = s
    ? [
        {
          label: "Welcome Page",
          icon: <Hand size={17} aria-hidden="true" />,
          run: go(pageHash("Welcome")),
        },
        {
          label: "Take the Tour",
          icon: <Route size={17} aria-hidden="true" />,
          run: () => startTour(),
        },
        ...(pageTour
          ? [
              {
                label: "Tour of This Page",
                hint: `${pageTour.place ?? pageTitle(pageTour.page!)} · ${minutesText(pageTour)}`,
                icon: <Footprints size={17} aria-hidden="true" />,
                run: () => startTour(pageTour.id),
              },
            ]
          : []),
        ...(total
          ? [
              {
                label: "Setup Checklist",
                hint: `${finished} of ${total} done`,
                icon: <ListChecks size={17} aria-hidden="true" />,
                run: () => {
                  if (s.checklist.dismissed)
                    void changeOnboarding({ checklistDismissed: false }).catch(
                      () => {},
                    );
                  location.hash = pageHash("Welcome");
                },
              },
            ]
          : []),
        {
          label: "What's New",
          ...(s.news ? { hint: "New" } : {}),
          icon: <Sparkles size={17} aria-hidden="true" />,
          run: openWhatsNew,
        },
      ]
    : [];
  const reference: Entry[] = [
    {
      label: "Documentation",
      icon: <BookOpen size={17} aria-hidden="true" />,
      run: go(wikiHash()),
    },
    {
      label: "Keyboard Shortcuts",
      icon: <Keyboard size={17} aria-hidden="true" />,
      run: () => setKeys(true),
    },
    {
      label: "Help Hints on This Page",
      hint: look.help ? "On" : "Off",
      icon: <Lightbulb size={17} aria-hidden="true" />,
      checked: look.help,
      run: () => choose({ help: !look.help }),
    },
  ];
  function onKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.stopPropagation();
      return close();
    }
    if (e.key === "Tab") return setOpen(false);
    const items = Array.from(
      e.currentTarget.querySelectorAll<HTMLElement>("[role^=menuitem]"),
    );
    const at = items.indexOf(document.activeElement as HTMLElement),
      n = items.length;
    const next =
      e.key === "ArrowDown"
        ? (at + 1) % n
        : e.key === "ArrowUp"
          ? (at - 1 + n) % n
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? n - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    items[next].focus();
  }
  const group = (title: string, entries: Entry[]) => (
    <div role="group" aria-labelledby={`${id}-${title.replace(/ /g, "-")}`}>
      <p id={`${id}-${title.replace(/ /g, "-")}`} className="help-menu-title">
        {title}
      </p>
      {entries.map((x) => (
        <button
          key={x.label}
          type="button"
          role={x.checked === undefined ? "menuitem" : "menuitemcheckbox"}
          aria-checked={x.checked}
          tabIndex={-1}
          onClick={() => {
            // Focus goes back to Help first, so what opens next (the tour,
            // What's New) returns it there when it closes.
            if (x.checked === undefined) close();
            x.run();
          }}
        >
          {x.icon}
          <span>{x.label}</span>
          {x.hint && <small>{x.hint}</small>}
        </button>
      ))}
    </div>
  );
  return (
    <div className="help-anchor" data-tour="help">
      <button
        ref={button}
        type="button"
        className="header-toggle header-help"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        title="Help: tours, the welcome page and the documentation"
        onClick={() => setOpen(!open)}
      >
        <CircleHelp size={20} aria-hidden="true" />
        <span>Help</span>
      </button>
      {open && (
        <div
          ref={menu}
          id={id}
          className="help-menu"
          role="menu"
          aria-label="Help"
          onKeyDown={onKeyDown}
        >
          {start.length > 0 && group("Getting Started", start)}
          {group("Reference", reference)}
        </div>
      )}
      {keys && (
        <Modal title="Keyboard Shortcuts" onClose={() => setKeys(false)}>
          <dl className="ob-keys">
            {shortcuts.map(([combo, what]) => (
              <div key={what}>
                <dt>
                  {combo.map((k) => (
                    <kbd key={k}>{k}</kbd>
                  ))}
                </dt>
                <dd>{what}</dd>
              </div>
            ))}
          </dl>
        </Modal>
      )}
    </div>
  );
}

const shortcuts: [string[], string][] = [
  [["Ctrl", "K"], "Search pages, servers and commands"],
  [["Ctrl", "Enter"], "In search: open the search page"],
  [["Tab"], "Move to the next control; Shift and Tab moves back"],
  [["Esc"], "Close the open menu, panel, dialog or tour"],
  [["←", "→"], "Move between tabs, or between the steps of a tour"],
];
