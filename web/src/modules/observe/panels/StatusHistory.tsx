// Status history: a grid of periodic states with text in the cells.
import { StatesPanel } from "./states";
import type { PanelProps } from "./types";

export default function StatusHistoryPanel(props: PanelProps) {
  return <StatesPanel {...props} mode="history" />;
}
