import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState } from "react";
import { Pencil } from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { ResourceHeader, Tabs, type Crumb } from "../../components/workspace";
import { getSSHServer, type SSHServer } from "./api";
import FileManager from "./FileManager";
import { SSHServerDialog, type LinkTarget } from "./SSHServers";

/** SSHServerWorkspace is an SSH Server's page, #ssh/<id>/files: its files
 * over SFTP, starting in its start folder. */
export default function SSHServerWorkspace({
  id,
  tab,
  crumbs,
  agents,
  onTab,
  onOpenServer,
}: {
  id: string;
  tab: string;
  crumbs: Crumb[];
  agents: LinkTarget[];
  onTab: (tab: string) => void;
  onOpenServer: (environment: string) => void;
}) {
  const [server, setServer] = useState<SSHServer | null>(null),
    [error, setError] = useState(""),
    [edit, setEdit] = useState(false);
  async function load() {
    try {
      setServer(await getSSHServer(id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const latest = useRef(load);
  latest.current = load;
  useEffect(() => {
    setServer(null);
    void latest.current();
    const timer = setInterval(() => {
      if (document.visibilityState !== "hidden") void latest.current();
    }, 15000);
    return () => clearInterval(timer);
  }, [id]);
  if (!server)
    return (
      <div className="workspace-page">
        <ResourceHeader crumbs={crumbs} title="SSH Server" kind="SSH Server" />
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </div>
    );
  const linked = agents.find((a) => a.id === server.environment);
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[...crumbs.slice(0, -1), { label: server.name }]}
        title={server.name}
        kind="SSH Server"
        meta={
          <>
            <span className="mono">
              {server.host}
              {server.port === 22 ? "" : ":" + server.port}
            </span>
            {" · "}
            {server.credentialName
              ? "Logs in with " + server.credentialName
              : "Its SSH Credential was deleted"}
            {linked && (
              <>
                {" · linked to "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => onOpenServer(linked.id)}
                >
                  {linked.name}
                </button>
              </>
            )}
          </>
        }
        actions={
          <button type="button" onClick={() => setEdit(true)}>
            <Pencil size={17} aria-hidden="true" />
            Edit SSH Server
          </button>
        }
      />
      <ErrorBox error={error} />
      <Tabs
        label={`${server.name} sections`}
        tabs={[{ id: "files", label: "Files" }]}
        active={tab === "files" ? tab : "files"}
        onChange={onTab}
      >
        <FileManager key={server.id} server={server} />
      </Tabs>
      {edit && (
        <SSHServerDialog
          server={server}
          agents={agents}
          onSaved={setServer}
          onClose={() => setEdit(false)}
        />
      )}
    </div>
  );
}
