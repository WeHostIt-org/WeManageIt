// News stories, passed in options.items by the page.
import { NewsView } from "./lists";
import type { PanelProps } from "./types";

export default function NewsPanel(props: PanelProps) {
  return <NewsView {...props} />;
}
