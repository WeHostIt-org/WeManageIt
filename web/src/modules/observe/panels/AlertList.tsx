// Alert list: rule states, passed in options.items by the page.
import { AlertListView } from "./lists";
import type { PanelProps } from "./types";

export default function AlertListPanel(props: PanelProps) {
  return <AlertListView {...props} />;
}
