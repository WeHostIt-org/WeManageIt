import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { SandboxFields } from "../actions/SandboxFields";
import type { Workspace } from "../workspaces/shared";
import { limitsText, useLibrary, type SandboxTemplate } from "./library";

export type LibraryTabProps = {
  workspace: Workspace;
  edit: boolean;
  adding: boolean;
  onAdded: () => void;
};

const blank: SandboxTemplate = {
  id: "",
  name: "",
  description: "",
  image: "",
  environmentId: "",
  environment: "",
  timeoutSeconds: 1800,
  profile: { network: "full", memoryMb: 4096, cpus: 2, pids: 512 },
  version: 0,
  updatedAt: "",
  updatedBy: "",
};

export function useDockerServers() {
  const [servers, setServers] = useState<Environment[]>([]);
  useEffect(() => {
    api<Environment[]>("/environments")
      .then((l) => setServers(l.filter((s) => s.kind === "docker")))
      .catch(() => {});
  }, []);
  return servers;
}

export function SandboxTemplates({
  workspace,
  edit,
  adding,
  onAdded,
}: LibraryTabProps) {
  const { list, error, reload } = useLibrary("sandboxes", workspace.id);
  const [editing, setEditing] = useState<SandboxTemplate | null>(null);
  const shown = adding ? blank : editing;
  const close = () => {
    setEditing(null);
    onAdded();
  };
  return (
    <>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading templates…" />
      ) : list.length === 0 ? (
        <Empty title="No Sandbox Templates Yet">
          <span className="help-text">
            A template says which container a script or an agent runs in: its
            image, limits, network and server.
          </span>
        </Empty>
      ) : (
        <TableWrap label="Sandbox templates">
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Image</th>
                <th scope="col">Limits</th>
                <th scope="col">Network</th>
                <th scope="col">Where</th>
                {edit && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id}>
                  <th scope="row" data-label="Name">
                    {t.name}
                    {t.description && (
                      <small className="muted al-sub">{t.description}</small>
                    )}
                  </th>
                  <td data-label="Image">
                    {t.image ? <code>{t.image}</code> : "The Script's Own"}
                  </td>
                  <td data-label="Limits">{limitsText(t)}</td>
                  <td data-label="Network">
                    {t.profile.network === "none" ? "None" : "Full"}
                  </td>
                  <td data-label="Where">
                    {t.environmentId
                      ? t.environment || "A Server That Is Gone"
                      : "Default Server"}
                  </td>
                  {edit && (
                    <td data-label="Actions" className="row-actions">
                      <button
                        className="text-button"
                        aria-label={"Edit " + t.name}
                        onClick={() => setEditing(t)}
                      >
                        Edit
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <p className="muted">
        Choose a template in a script's Isolation settings, a Flow step or a
        Coding Agent. Changing one changes every run that starts after it.
      </p>
      {shown && (
        <TemplateForm
          key={shown.id}
          workspace={workspace}
          template={shown}
          onClose={close}
          onSaved={() => {
            close();
            void reload();
          }}
        />
      )}
    </>
  );
}

function TemplateForm({
  workspace,
  template,
  onClose,
  onSaved,
}: {
  workspace: Workspace;
  template: SandboxTemplate;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [t, setT] = useState(template),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const servers = useDockerServers();
  const set = (patch: Partial<SandboxTemplate>) => setT({ ...t, ...patch });
  const send = (request: Promise<unknown>) => {
    setBusy(true);
    request
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={t.id ? "Edit Sandbox Template" : "New Sandbox Template"}
      onClose={onClose}
      wide
    >
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          const { mode: _, ...profile } = t.profile;
          const body = {
            name: t.name,
            description: t.description,
            image: t.image.trim(),
            environmentId: t.environmentId,
            timeoutSeconds: t.timeoutSeconds,
            profile,
          };
          send(
            t.id
              ? api("/agent-library/sandboxes/" + t.id, "PUT", {
                  ...body,
                  version: t.version,
                })
              : api("/agent-library/sandboxes", "POST", {
                  ...body,
                  workspaceId: workspace.id,
                }),
          );
        }}
      >
        <ErrorBox error={error} />
        <div className="cn-row">
          <Field label="Name">
            <input
              value={t.name}
              maxLength={80}
              required
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Description">
            <input
              value={t.description}
              maxLength={300}
              onChange={(e) => set({ description: e.target.value })}
            />
          </Field>
        </div>
        <div className="cn-row">
          <Field
            label="Image"
            hint="Empty uses the script's own image, and node:24-bookworm for a Coding Agent."
          >
            <input
              value={t.image}
              placeholder="node:24-bookworm"
              onChange={(e) => set({ image: e.target.value })}
            />
          </Field>
          <Field label="Server">
            <select
              value={t.environmentId}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">Default Docker Server</option>
              {t.environmentId &&
                !servers.some((s) => s.id === t.environmentId) && (
                  <option value={t.environmentId}>
                    {t.environment || "A Server That Is Gone"}
                  </option>
                )}
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Time Limit (minutes)" hint="0 is no limit of its own.">
            <input
              type="number"
              min={0}
              max={1440}
              value={Math.round(t.timeoutSeconds / 60)}
              onChange={(e) =>
                set({ timeoutSeconds: Number(e.target.value) * 60 })
              }
            />
          </Field>
        </div>
        <SandboxFields
          template
          value={t.profile}
          kind="container"
          inherit=""
          onChange={(profile) => set({ profile })}
        />
        <div className="form-actions">
          {t.id && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                send(
                  api("/agent-library/sandboxes/" + t.id + "/archive", "POST"),
                )
              }
            >
              Remove Template
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !t.name.trim()}>
            {busy ? "Saving…" : "Save Template"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
