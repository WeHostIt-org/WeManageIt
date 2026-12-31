// The state of a pipeline or job: never told by color alone.
import {
  Ban,
  CircleCheck,
  CircleDashed,
  CircleSlash,
  Clock,
  Hand,
  LoaderCircle,
  OctagonX,
} from "lucide-react";
import { stateName, type State } from "./model";

const icons = {
  running: LoaderCircle,
  queued: Clock,
  waiting: Hand,
  failed: OctagonX,
  passed: CircleCheck,
  canceled: Ban,
  skipped: CircleSlash,
  pending: CircleDashed,
};
const tones: Record<State, string> = {
  running: "ci-running",
  queued: "neutral",
  waiting: "warn",
  failed: "bad",
  passed: "good",
  canceled: "neutral",
  skipped: "neutral",
  pending: "neutral",
};

export function StateText({ state, text }: { state: State; text?: string }) {
  const Icon = icons[state];
  return (
    <span className={"status-text " + tones[state]}>
      <Icon size={16} aria-hidden="true" />
      {text ?? stateName[state]}
    </span>
  );
}
