import { LoadingPlaceholder } from "../../../components/Skeleton";
// Observe › Ingestion › Profiles (administrators): where profiles come
// from. The status of the store, the Alloy Gateways and the Profilers, and
// the Profile Targets the Gateway scrapes (Go apps serving /debug/pprof).
import { useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Ago, Panel, Status, type Tone } from "../../../components/workspace";
import { LiveForm, Note, useLiveForm, useLoad } from "../pages/common";
import {
  liveKeys,
  loadStatus,
  type ProfileTarget,
  type ProfileTargetInput,
} from "./api";
import { HelpTip } from "../../../components/HelpTip";

const stateTone = (s: string): Tone =>
  /running|healthy|ok/i.test(s)
    ? "good"
    : /unhealthy|failed|error/i.test(s)
      ? "bad"
      : s
        ? "neutral"
        : "unknown";
const stateWord = (s: string) =>
  s ? s.charAt(0).toUpperCase() + s.slice(1) : "Unknown";

export function ProfilesTab({ environments }: { environments: Environment[] }) {
  return (
    <>
      <ProfilesStatusBlock />
      <ProfileTargets environments={environments} />
    </>
  );
}

function ProfilesStatusBlock() {
  const s = useLoad(loadStatus, [], {
    keys: [...liveKeys, "api:/observe/collectors*"],
  });
  const st = s.data;
  const stale = (st?.gateways ?? []).filter((g) => !g.profiles);
  return (
    <Panel
      title="Status"
      meta={
        <HelpTip as="span" doc="observe">
          The store, the collectors that send profiles, and the Profilers
        </HelpTip>
      }
    >
      <ErrorBox error={s.error} />
      {!st && !s.error && (
        <LoadingPlaceholder label="Reading the status…" kind="detail" />
      )}
      {st && (
        <>
          <dl className="facts">
            <div>
              <dt>Store</dt>
              <dd>
                {st.store.installed ? (
                  <Status tone={stateTone(st.store.state)}>
                    Pyroscope on {st.store.server || "Core"}:{" "}
                    {stateWord(st.store.state)}
                  </Status>
                ) : (
                  <>
                    <Status tone="warn">Not installed</Status>{" "}
                    <a className="button" href="#Marketplace">
                      Install the Pyroscope Add-on
                    </a>
                  </>
                )}
              </dd>
            </div>
            <div>
              <dt>Alloy Gateways</dt>
              <dd>
                {(st.gateways ?? []).length === 0
                  ? "None installed. The Gateway scrapes Core's own profiles and the Profile Targets below."
                  : (st.gateways ?? []).map((g) => (
                      <span key={g.id} className="ox-detail">
                        {g.name} on {g.server}:{" "}
                        {g.profiles ? (
                          <Status tone="good">Collecting profiles</Status>
                        ) : (
                          <Status tone="warn">Not collecting profiles</Status>
                        )}
                      </span>
                    ))}
              </dd>
            </div>
          </dl>
          {stale.length > 0 && (
            <Note>
              Reinstall the Alloy Gateway to collect Core's profiles (
              {stale.map((g) => g.name).join(", ")}).
            </Note>
          )}
          <h3>Profilers</h3>
          {(st.profilers ?? []).length === 0 ? (
            <p className="muted">
              No Server has a Profiler.{" "}
              <HelpTip as="span" doc="observe">
                Profile This Server on a Server's Observe tab installs one, for
                whole-host CPU profiles.
              </HelpTip>
            </p>
          ) : (
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Profilers"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Server</th>
                    <th scope="col">Add-on</th>
                    <th scope="col">State</th>
                  </tr>
                </thead>
                <tbody>
                  {(st.profilers ?? []).map((p) => (
                    <tr key={p.id}>
                      <th scope="row">{p.server}</th>
                      <td>{p.name}</td>
                      <td>
                        <Status tone={stateTone(p.status)}>
                          {stateWord(p.status)}
                        </Status>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </Panel>
  );
}

function ProfileTargets({ environments }: { environments: Environment[] }) {
  const list = useLoad(
    () =>
      api<ProfileTarget[] | null>("/observe/profiles/targets").then(
        (x) => x ?? [],
      ),
    [],
    {
      keys: ["api:/observe/profiles/targets"],
    },
  );
  const [editing, setEditing] = useState<ProfileTarget | "new" | null>(null);
  const [error, setError] = useState("");
  const serverName = (t: ProfileTarget) =>
    t.server ||
    environments.find((e) => e.id === t.environmentId)?.name ||
    (t.environmentId ? t.environmentId : "");
  return (
    <Panel
      title="Profile Targets"
      meta={
        <HelpTip as="span" doc="observe">
          Go applications serving /debug/pprof that the Alloy Gateway scrapes
          every 15 s
        </HelpTip>
      }
      action={
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" /> New Profile Target
        </button>
      }
      flush
    >
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <div className="ox-pad">
          <Empty
            title="No Profile Targets"
            action={
              <button type="button" onClick={() => setEditing("new")}>
                New Profile Target
              </button>
            }
          >
            Add a Go application's address (http://host:port) to scrape its
            profiles.
          </Empty>
        </div>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Profile Targets"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">URL</th>
                <th scope="col">Server</th>
                <th scope="col">Enabled</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((t) => (
                <tr key={t.id}>
                  <th scope="row">
                    {t.service}
                    <span className="ox-detail">
                      Changed <Ago at={t.updatedAt} />
                      {t.createdBy ? ` · added by ${t.createdBy}` : ""}
                    </span>
                  </th>
                  <td className="ox-mono">{t.url}</td>
                  <td>
                    {serverName(t) || (
                      <span className="muted">None (administrators only)</span>
                    )}
                  </td>
                  <td>
                    {t.enabled ? (
                      <Status tone="good">Enabled</Status>
                    ) : (
                      <Status tone="neutral">Disabled</Status>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        type="button"
                        onClick={() => setEditing(t)}
                        aria-label={`Edit ${t.service}`}
                      >
                        Edit
                      </button>
                      <button
                        type="button"
                        aria-label={`Delete ${t.service}`}
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: `Delete Profile Target “${t.service}” (${t.url})?`,
                              body: "The Gateway stops scraping it.",
                              confirmLabel: "Delete Profile Target",
                              danger: true,
                            })
                          )
                            api(
                              `/observe/profiles/targets/${encodeURIComponent(t.id)}`,
                              "DELETE",
                            )
                              .then(() => list.reload())
                              .catch((e) => setError(message(e)));
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <TargetForm
          target={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </Panel>
  );
}

const targetInit = (t: ProfileTarget): ProfileTargetInput => ({
  service: t.service,
  url: t.url,
  environmentId: t.environmentId,
  enabled: t.enabled,
});

function TargetForm({
  target,
  latest,
  environments,
  onClose,
  onSaved,
}: {
  target: ProfileTarget | null;
  latest: ProfileTarget | null | undefined;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [t, setT] = useState<ProfileTargetInput>(
    target
      ? targetInit(target)
      : { service: "", url: "", environmentId: "", enabled: true },
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // Saving sends the version the form was filled from, so a change made
  // elsewhere meanwhile is refused (409) rather than overwritten.
  const live = useLiveForm(latest, {
    values: t,
    init: targetInit,
    apply: setT,
    version: (x) => x.version,
  });
  const save = () => {
    if (!/^https?:\/\/[^/\s]+/i.test(t.url.trim())) {
      setError(
        "The URL must start with http:// or https:// and name a host, such as http://api:6060.",
      );
      return;
    }
    setBusy(true);
    const body = { ...t, service: t.service.trim(), url: t.url.trim() };
    (target
      ? api(
          `/observe/profiles/targets/${encodeURIComponent(target.id)}`,
          "PUT",
          { ...body, version: live.base?.version ?? target.version },
        )
      : api("/observe/profiles/targets", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={target ? `Edit ${target.service}` : "New Profile Target"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <Field
          label="Service name"
          hint="Profiles are labelled service_name with it."
        >
          <input
            value={t.service}
            onChange={(e) => setT({ ...t, service: e.target.value })}
            required
          />
        </Field>
        <Field
          label="URL"
          hint="http(s)://host:port the Alloy Gateway can reach; add a path prefix if /debug/pprof is not at the root"
          keepHint
        >
          <input
            type="url"
            value={t.url}
            placeholder="http://api:6060"
            onChange={(e) => setT({ ...t, url: e.target.value })}
            required
          />
        </Field>
        <Field
          helpDoc="observe"
          label="Server"
          hint="Labels the profiles with the Server, so people who may read it see them. Without one only administrators do."
        >
          <select
            value={t.environmentId}
            onChange={(e) => setT({ ...t, environmentId: e.target.value })}
          >
            <option value="">None (administrators only)</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={t.enabled}
            onChange={(e) => setT({ ...t, enabled: e.target.checked })}
          />
          Enabled
        </label>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {target ? "Save" : "Add the Target"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
