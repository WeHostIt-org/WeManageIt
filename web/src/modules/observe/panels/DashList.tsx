// Dashboard list, passed in options.items by the page.
import { DashListView } from "./lists";
import type { PanelProps } from "./types";

export default function DashListPanel(props: PanelProps) {
  return <DashListView {...props} />;
}
