// RunHelp is Help with AI on a failed execution (docs/AI-ASSISTANT.md,
// Error Help and Logs): the end of its output and a few facts, shared only
// after the person has seen them and sends them.
import { AIHelpButton } from "../ai/assistant/AIHelp";
import { seconds, spell, type Job } from "./model";

/** failureText is the end of a failed execution's output. */
export const failureText = (job: Job) =>
  (job.output ?? "").slice(-4000).trim() ||
  `The execution ${job.state} without output.`;

export function RunHelp({ job }: { job: Job }) {
  if (job.state !== "failed" || job.scrubbed) return null;
  return (
    <div className="form-actions">
      <AIHelpButton
        kind="error"
        node="automation/executions"
        title={job.label}
        item={{ kind: "execution", id: job.id, name: job.label }}
        error={failureText(job)}
        details={{
          Kind: job.kind,
          "Started by": job.actor,
          Duration: spell(seconds(job)),
        }}
      />
    </div>
  );
}
