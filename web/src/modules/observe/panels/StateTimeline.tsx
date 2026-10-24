// State timeline: state bands per series, with mapped state names inside.
import { StatesPanel } from "./states";
import type { PanelProps } from "./types";

export default function StateTimelinePanel(props: PanelProps) {
  return <StatesPanel {...props} mode="timeline" />;
}
