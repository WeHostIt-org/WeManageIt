// ActionGroup is the shared shape for what can be done to one thing, in a
// table row, on a card or in a page header: at most two labelled buttons for
// the actions people come for, and a menu for the rest, where destructive
// actions sit in a group of their own (RowMenu). A destructive action given
// as a main one goes to the menu all the same.
//
// DangerGroup is the same separation for a toolbar, whose buttons all show:
// destructive buttons, labelled, after a rule and at the end.
import type { ReactNode } from "react";
import { Button } from "./Button";
import RowMenu, { type RowAction } from "./RowMenu";

export type GroupAction = RowAction & {
  /** primary gives the button the page's or card's primary style. */
  primary?: boolean;
  /** name is the full accessible name, when "label target" does not read
   * well. It must contain the label's words. */
  name?: string;
  /** href makes the action a download link instead of a button. */
  href?: string;
  download?: string;
};

export const maxMain = 2;

/** arrangeActions decides what shows as a button and what goes to the menu:
 * the first two routine main actions show, everything else is in the menu. */
export function arrangeActions(main: GroupAction[], more: RowAction[] = []) {
  const routine = main.filter((a) => !a.danger);
  return {
    buttons: routine.slice(0, maxMain),
    menu: [
      ...routine.slice(maxMain),
      ...more,
      ...main.filter((a) => a.danger),
    ] as RowAction[],
  };
}

export default function ActionGroup({
  target,
  main,
  more = [],
  variant = "row",
}: {
  /** target is the name of what the actions act on. */
  target: string;
  main: GroupAction[];
  more?: RowAction[];
  /** row is compact; card and header show the word More, and a header's
   * buttons do not repeat the name the header already gives. */
  variant?: "row" | "card" | "header";
}) {
  const { buttons, menu } = arrangeActions(main, more);
  return (
    <div className={"action-group " + variant}>
      {buttons.map((a) => {
        const Icon = a.icon;
        const name =
          variant === "header" ? a.name : (a.name ?? `${a.label} ${target}`);
        const content = (
          <>
            {Icon && <Icon size={16} aria-hidden="true" />}
            {a.label}
          </>
        );
        return a.href ? (
          <a
            key={a.label}
            className="button"
            href={a.href}
            download={a.download}
            aria-label={name}
          >
            {content}
          </a>
        ) : (
          <Button
            key={a.label}
            type="button"
            className={a.primary ? "primary" : ""}
            aria-label={name}
            disabled={a.disabled}
            title={a.reason}
            onClick={a.onSelect}
          >
            {content}
          </Button>
        );
      })}
      <RowMenu
        label={"More actions for " + target}
        actions={menu}
        text={variant === "row" ? undefined : "More"}
      />
    </div>
  );
}

export function DangerGroup({ children }: { children: ReactNode }) {
  return (
    <div className="danger-group" role="group" aria-label="Destructive actions">
      {children}
    </div>
  );
}
