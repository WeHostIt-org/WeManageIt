// EnvironmentSetup is an environment's setup steps, from its card: the
// engine, the agent, metrics and a backup policy, read when it opens.
import { useEffect, useState } from "react";
import { api, type Environment } from "../../lib/api";
import { Modal } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import SetupChecklist from "../../components/SetupChecklist";
import { environmentSteps } from "../../lib/setupsteps";

export default function EnvironmentSetup({
  environment: e,
  connected,
  onEdit,
  onClose,
}: {
  environment: Environment;
  connected: boolean;
  onEdit: () => void;
  onClose: () => void;
}) {
  const [facts, setFacts] = useState<{
    metrics: boolean | null;
    policies: number | null;
  } | null>(null);
  useEffect(() => {
    let live = true;
    void Promise.all([
      api<{ environmentId: string; latest: unknown }[]>("/monitoring")
        .then((all) => !!all.find((s) => s.environmentId === e.id)?.latest)
        .catch(() => null),
      api<{ environmentId: string; enabled: boolean }[]>("/backup-policies")
        .then(
          (all) =>
            all.filter((p) => p.enabled && p.environmentId === e.id).length,
        )
        .catch(() => null),
    ]).then(([metrics, policies]) => live && setFacts({ metrics, policies }));
    return () => {
      live = false;
    };
  }, [e.id]);
  // A step on another page closes the dialog as it opens.
  useEffect(() => {
    window.addEventListener("hashchange", onClose);
    return () => window.removeEventListener("hashchange", onClose);
  }, [onClose]);
  return (
    <Modal title={`Setup of ${e.name}`} onClose={onClose}>
      {!facts ? (
        <LoadingPlaceholder label="Checking what is set up…" inset />
      ) : (
        <SetupChecklist
          id={"environment." + e.id}
          title="Setup for This Environment"
          steps={environmentSteps(
            {
              id: e.id,
              name: e.name,
              agent: !!e.connection || e.endpoint.startsWith("agent://"),
            },
            { connected, ...facts },
            onEdit,
          )}
        />
      )}
    </Modal>
  );
}
