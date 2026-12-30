import { useSyncExternalStore } from "react";
import { CircleHelp } from "lucide-react";
import {
  helpGuides,
  helpLink,
  helpPage,
  onHelpPage,
  pageGuides,
} from "../lib/help-docs";

// PageGuide is the "?" beside a page's title that opens the page's guide.
// A title whose explanation already has a "?" (HelpTip) shows that one
// instead (accessibility.css): it links to the same guide.
export function PageGuide() {
  const page = useSyncExternalStore(onHelpPage, helpPage, helpPage);
  if (!helpGuides() || !pageGuides[page]) return null;
  return (
    <a
      className="page-guide"
      href={helpLink(undefined, undefined, page)}
      aria-label="Help: open the guide for this page"
      title="Open the guide for this page"
    >
      <CircleHelp aria-hidden="true" />
    </a>
  );
}
