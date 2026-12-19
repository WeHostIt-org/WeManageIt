// AI Knowledge (docs/AI-ASSISTANT.md, Knowledge Store): what the store
// holds and its indexing, for administrators. The store's switch stays on
// AI Policy with the other switches.
import { KnowledgeStatus } from "./KnowledgeStatus";
import { SectionTitle } from "../../components/ui";

export default function AIKnowledge({
  onOpen,
}: {
  onOpen: (page: "AI policy") => void;
}) {
  return (
    <section className="page ai-knowledge-page">
      <SectionTitle
        helpDoc="ai.assistant"
        eyebrow="Artificial Intelligence"
        title="AI Knowledge"
        description="The passages the assistant searches by meaning: Docs pages, Runbooks, incidents and recovery plans, each checked again as the person asking."
      />
      <p className="muted">
        The Knowledge store is turned on and off in{" "}
        <button
          type="button"
          className="link-button"
          onClick={() => onOpen("AI policy")}
        >
          AI Policy
        </button>
        . Passages keep in step with edits, moves, deletions and rights; Index
        Again reads every source anew.
      </p>
      <KnowledgeStatus canEdit />
    </section>
  );
}
