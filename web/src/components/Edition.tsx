// What a standalone app (docs/EDITIONS.md) shows about itself: the Not
// Included card, in place of a page or control the full WeManageIt runs,
// and the About card in Settings. The full edition shows neither.
import type { ReactNode } from "react";
import { BookOpen, Info, PackageX } from "lucide-react";
import {
  editionRuns,
  isStandalone,
  useEdition,
  type Edition,
} from "../lib/edition";
import { wikiHash } from "../lib/wiki";
import { HelpTip } from "./HelpTip";

/** The Wiki's guide to moving a standalone app to the full WeManageIt. */
export const upgradeGuide = wikiHash("editions", "switching-editions");

const openGuide = () => {
  location.hash = upgradeGuide;
};

/** NotIncluded stands where a standalone app leaves out a page or a
 * control of the full WeManageIt: it says what is missing and why, so
 * nothing leads to an error or an empty page. children explains what is
 * missing; action replaces Read The Upgrade Guide with the place's own
 * next step. */
export function NotIncluded({
  edition,
  children,
  action,
  secondary,
}: {
  edition: Edition;
  children: ReactNode;
  action?: ReactNode;
  secondary?: ReactNode;
}) {
  return (
    <section
      className="panel not-included"
      aria-label={"Not included in " + edition.product}
    >
      <h3>
        <PackageX size={20} aria-hidden="true" />
        Not Included In {edition.product}
      </h3>
      <p className="muted">{children}</p>
      <div className="button-row">
        {action ?? (
          <button type="button" onClick={openGuide}>
            <BookOpen size={16} aria-hidden="true" />
            Read The Upgrade Guide
          </button>
        )}
        {secondary}
      </div>
    </section>
  );
}

/** NotIncludedPage stands in the page area when the address names a page
 * the edition does not show. */
export function NotIncludedPage({
  edition,
  title,
  homeLabel,
  onHome,
}: {
  edition: Edition;
  /** The page's title, as the sidebar of the full WeManageIt shows it. */
  title: string;
  homeLabel: string;
  onHome: () => void;
}) {
  return (
    <div className="not-included-page">
      <NotIncluded
        edition={edition}
        secondary={
          <button type="button" className="primary" onClick={onHome}>
            {homeLabel}
          </button>
        }
      >
        {title} is part of the full {edition.family}.{" "}
        <HelpTip as="span">
          Switching to the full {edition.family} image on the same database adds
          this page and keeps everything you have here.
        </HelpTip>
      </NotIncluded>
    </div>
  );
}

/** EditionAbout is the About card in Settings: which app this is, that it
 * is part of WeManageIt, and how to move to the full product. Information
 * only: nothing here changes the installation. */
export function EditionAbout() {
  const edition = useEdition();
  if (!isStandalone(edition)) return null;
  return (
    <section className="panel" aria-label={"About " + edition.product}>
      <h3>
        <Info size={20} aria-hidden="true" />
        {edition.product} Is Part Of {edition.family}
      </h3>
      <HelpTip className="muted">
        This app runs {editionRuns(edition)} of {edition.family} on their own.
        Your data uses the same database layout, so you can switch to the full{" "}
        {edition.family} image later and keep everything.
      </HelpTip>
      <div className="button-row">
        <button type="button" onClick={openGuide}>
          <BookOpen size={16} aria-hidden="true" />
          Read The Upgrade Guide
        </button>
      </div>
    </section>
  );
}
