// The Agent Library (docs/AGENT-LIBRARY.md): what the AI agents of a
// workspace share. Configurations are agents to use in Flows, templates
// the containers agents and scripts run in, and volumes the files they
// keep between runs.
import { useState } from "react";
import { Plus } from "lucide-react";
import { Tabs } from "../../components/workspace";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import { Configurations } from "./Configurations";
import { SandboxTemplates } from "./SandboxTemplates";
import { Volumes } from "./Volumes";
import type { LibraryKind } from "./library";
import "../connections/connections.css";
import "./agentlib.css";

const tabs: { id: LibraryKind; label: string; add: string }[] = [
  {
    id: "configurations",
    label: "Configurations",
    add: "New Configuration",
  },
  { id: "sandboxes", label: "Sandbox Templates", add: "New Template" },
  { id: "volumes", label: "Volumes", add: "New Volume" },
];

export default function AgentLibrary({ workspace }: { workspace: Workspace }) {
  const [tab, setTab] = useState<LibraryKind>("configurations"),
    [adding, setAdding] = useState(false);
  const edit = ["developer", "admin", "owner"].includes(workspace.role);
  const props = {
    workspace,
    edit,
    adding,
    onAdded: () => setAdding(false),
  };
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Agent Library"
        helpDoc="agent-library"
        description="What AI agents in this workspace share. Flows and sessions use these by name."
        action={
          edit ? (
            <button className="primary" onClick={() => setAdding(true)}>
              <Plus size={18} aria-hidden="true" />
              {tabs.find((t) => t.id === tab)?.add}
            </button>
          ) : undefined
        }
      />
      <Tabs
        label="Agent Library"
        tabs={tabs}
        active={tab}
        onChange={(id) => {
          setAdding(false);
          setTab(id as LibraryKind);
        }}
      >
        {tab === "configurations" && (
          <Configurations key={workspace.id} {...props} />
        )}
        {tab === "sandboxes" && (
          <SandboxTemplates key={workspace.id} {...props} />
        )}
        {tab === "volumes" && <Volumes key={workspace.id} {...props} />}
      </Tabs>
    </>
  );
}
