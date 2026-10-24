// Annotations list, passed in options.items by the page.
import { AnnoListView } from "./lists";
import type { PanelProps } from "./types";

export default function AnnoListPanel(props: PanelProps) {
  return <AnnoListView {...props} />;
}
