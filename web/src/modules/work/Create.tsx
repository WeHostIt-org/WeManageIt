import { useWorkHash } from "./store";
import { CreateIssue } from "./Issues";
import { can, openIssue } from "./model";
import { useCatalog } from "./ui";
import { lastProject } from "../../lib/workroute";
import { ErrorBox, Modal } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";

/** WorkCreate is the sidebar's Create Issue: in the project that is open,
 * else the one opened last. */
export default function WorkCreate({
  project,
  onClose,
}: {
  project: string;
  onClose: () => void;
}) {
  useWorkHash();
  const catalog = useCatalog();
  const projects = (catalog.projects ?? []).filter(
    (p) => can(p, "create") && !p.archivedAt,
  );
  if (!catalog.projects)
    return (
      <Modal title="Create Issue" onClose={onClose}>
        <ErrorBox error={catalog.error} />
        {!catalog.error && <LoadingPlaceholder label="Loading projects" />}
      </Modal>
    );
  return (
    <CreateIssue
      projects={projects}
      types={catalog.types}
      fields={catalog.fields}
      project={
        projects.some((p) => p.key === project)
          ? project
          : lastProject(projects)?.key
      }
      onClose={onClose}
      onCreated={(i) => {
        onClose();
        openIssue(i.key);
      }}
    />
  );
}
