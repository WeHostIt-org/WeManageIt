// AI Providers (docs/AI.md): every provider with its adapter, whether it is
// local or cloud, and whether the person may use it. Administrators and
// Manage AI holders also see each provider's policy and its global and
// group keys (never their values), save and test them, and list models;
// administrators change the policy.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  cloudModeLabels,
  keyModeHelp,
  keyModeLabels,
  keyState,
  providerState,
  type KeyMode,
  type Policy,
  type Provider,
  type ProviderPolicy,
  type TestResult,
  type Tree,
} from "./model";
import { KeyDialog } from "./shared";

const adapterLabels: Record<string, string> = {
  anthropic: "Anthropic Messages",
  openai: "OpenAI Chat Completions",
  gemini: "Gemini",
  voyage: "Voyage Embeddings",
};

export default function AIProviders({ admin }: { admin: boolean }) {
  const [providers, setProviders] = useState<Provider[] | null>(null);
  const [policy, setPolicy] = useState<Policy | null>(null);
  const [groups, setGroups] = useState<Tree["groups"]>([]);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Provider | null>(null);
  const [keyFor, setKeyFor] = useState<Provider | null>(null);
  const [results, setResults] = useState<Record<string, TestResult>>({});
  const load = useCallback(async () => {
    try {
      const list = await api<Provider[]>("/ai/providers");
      setProviders(list);
      if (list.some((p) => p.policy)) {
        const [pol, tree] = await Promise.all([
          api<Policy>("/ai/policy"),
          api<Tree>("/ai/permissions/tree"),
        ]);
        setPolicy(pol);
        setGroups(tree.groups);
      }
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);
  const manager = !!providers?.some((p) => p.policy);

  async function test(p: Provider, source: string, groupId = "") {
    try {
      const r = await api<TestResult>(`/ai/providers/${p.name}/test`, "POST", {
        source,
        groupId,
      });
      setResults((x) => ({ ...x, [p.name]: r }));
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function removeKey(p: Provider, id: string, label: string) {
    if (
      !(await confirmAction({
        title: `Remove the ${label} Key for ${p.title}?`,
        body: "Calls that used it stop at once, unless another key applies.",
        confirmLabel: "Remove Key",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/ai/keys/${id}/remove`, "POST");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="page ai-provider-list">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="AI Providers"
        description="The model providers WeManageIt can talk to, where each runs, and who may use it."
      />
      <ErrorBox error={error} />
      <HelpTip doc="ai" section="Providers">
        Local providers (Ollama and OpenAI-compatible servers on your own
        network) are allowed for everyone with Use AI. Cloud providers are off
        until an administrator enables them for everyone or for chosen groups.
      </HelpTip>
      {providers &&
        providers.map((p) => {
          const s = providerState(p);
          const r = results[p.name];
          return (
            <Panel
              key={p.name}
              title={p.title}
              meta={
                <>
                  {p.locality === "local" ? "Local" : "Cloud"},{" "}
                  {adapterLabels[p.adapter] ?? p.adapter}
                </>
              }
              action={
                admin && (
                  <button type="button" onClick={() => setEditing(p)}>
                    Edit Policy
                  </button>
                )
              }
            >
              <dl className="facts">
                <div>
                  <dt>For You</dt>
                  <dd>
                    <Status tone={s.tone}>{s.text}</Status>
                  </dd>
                </div>
                <div>
                  <dt>Address</dt>
                  <dd className="mono ai-endpoint">
                    {p.endpoint ||
                      (p.locality === "local" && !p.policy
                        ? "On your network"
                        : "Not set")}
                  </dd>
                </div>
                {p.policy && (
                  <>
                    <div>
                      <dt>Cloud Use</dt>
                      <dd>
                        {p.locality === "local"
                          ? "Not needed: local"
                          : p.policy.cloudMode === "groups"
                            ? `Groups: ${p.policy.groups
                                .map(
                                  (g) =>
                                    groups.find((x) => x.id === g)?.name ?? g,
                                )
                                .join(", ")}`
                            : cloudModeLabels[p.policy.cloudMode]}
                      </dd>
                    </div>
                    <div>
                      <dt>Keys</dt>
                      <dd>{keyModeLabels[p.policy.keyMode]}</dd>
                    </div>
                    <div>
                      <dt>Allowed Models</dt>
                      <dd>
                        {p.policy.models.length
                          ? p.policy.models.join(", ")
                          : "Any"}
                      </dd>
                    </div>
                    <div>
                      <dt>People's Own Keys</dt>
                      <dd>{p.userKeys}</dd>
                    </div>
                  </>
                )}
              </dl>
              {p.why && <p className="muted small">{p.why}</p>}
              {manager && p.keys && (
                <>
                  <TableWrap label={`${p.title} shared keys`}>
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Key</th>
                          <th scope="col">State</th>
                          <th scope="col">Saved</th>
                          <th scope="col">
                            <span className="sr-only">Actions</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {p.keys.length === 0 && (
                          <tr>
                            <td colSpan={4} className="muted">
                              No global or group key.
                            </td>
                          </tr>
                        )}
                        {p.keys.map((k) => {
                          const label =
                            k.scope === "global"
                              ? "Global"
                              : `Group ${k.ownerName || k.owner}`;
                          return (
                            <tr key={k.id}>
                              <th scope="row" data-label="Key">
                                {label}
                              </th>
                              <td data-label="State">
                                <Status tone={keyState(k).tone}>
                                  {keyState(k).text}
                                </Status>
                                {k.testMessage && (
                                  <small className="muted ai-sub">
                                    {k.testMessage}
                                  </small>
                                )}
                              </td>
                              <td data-label="Saved">
                                <Ago at={k.rotatedAt ?? k.createdAt} />
                              </td>
                              <td data-label="Actions" className="row-actions">
                                <button
                                  type="button"
                                  onClick={() =>
                                    void test(p, k.scope, k.owner ?? "")
                                  }
                                >
                                  Test
                                </button>
                                <button
                                  type="button"
                                  className="danger"
                                  onClick={() => void removeKey(p, k.id, label)}
                                >
                                  Remove
                                </button>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </TableWrap>
                  <div className="toolbar">
                    <button type="button" onClick={() => setKeyFor(p)}>
                      Add Shared Key
                    </button>
                    {p.locality === "local" && (
                      <button
                        type="button"
                        onClick={() => void test(p, "none")}
                      >
                        Test Without Key
                      </button>
                    )}
                  </div>
                </>
              )}
              {r && (
                <div className="ai-test" role="status">
                  <Status tone={r.ok ? "good" : "bad"}>
                    {r.ok ? "Connection Works" : "Connection Failed"}
                  </Status>
                  <p className="small">{r.message}</p>
                  {r.models.length > 0 && (
                    <p className="small mono ai-models-list">
                      {r.models.map((m) => m.id).join(", ")}
                    </p>
                  )}
                </div>
              )}
            </Panel>
          );
        })}
      {editing?.policy && (
        <PolicyDialog
          provider={editing}
          policy={editing.policy}
          groups={groups}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {keyFor && (
        <SharedKey
          provider={keyFor}
          groups={groups}
          admin={admin}
          onClose={() => setKeyFor(null)}
          onSaved={() => void load()}
        />
      )}
    </section>
  );
}

function SharedKey({
  provider,
  groups,
  admin,
  onClose,
  onSaved,
}: {
  provider: Provider;
  groups: Tree["groups"];
  // Only administrators set the key for everyone.
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [scope, setScope] = useState<"global" | "group">(
    admin ? "global" : "group",
  );
  const [groupId, setGroupId] = useState(groups[0]?.id ?? "");
  return (
    <KeyDialog
      title={`Add a Shared ${provider.title} Key`}
      provider={provider.title}
      onClose={onClose}
      onSave={async (key) => {
        await api(`/ai/keys/${provider.name}`, "PUT", {
          key,
          scope,
          groupId: scope === "group" ? groupId : "",
        });
        onSaved();
      }}
    >
      <Field label="Used By">
        <select
          value={scope}
          onChange={(e) => setScope(e.target.value as "global" | "group")}
        >
          {admin && <option value="global">Everyone (Global Key)</option>}
          <option value="group" disabled={groups.length === 0}>
            One Group
          </option>
        </select>
      </Field>
      {scope === "group" && (
        <Field label="Group">
          <select value={groupId} onChange={(e) => setGroupId(e.target.value)}>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </Field>
      )}
    </KeyDialog>
  );
}

function PolicyDialog({
  provider,
  policy,
  groups,
  onClose,
  onSaved,
}: {
  provider: Provider;
  policy: ProviderPolicy;
  groups: Tree["groups"];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [cloudMode, setCloudMode] = useState(policy.cloudMode);
  const [chosen, setChosen] = useState<string[]>(policy.groups);
  const [keyMode, setKeyMode] = useState<KeyMode>(policy.keyMode);
  const [endpoint, setEndpoint] = useState(policy.endpoint);
  const [models, setModels] = useState(policy.models.join("\n"));
  const [defaultModel, setDefaultModel] = useState(policy.defaultModel);
  const [allowTenants, setAllowTenants] = useState(policy.allowTenants);
  const [error, setError] = useState("");
  const [stopped, setStopped] = useState<number | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const saved = await api<{ keysStopped: number }>(
        `/ai/policy/providers/${provider.name}`,
        "PUT",
        {
          cloudMode,
          groups: cloudMode === "groups" ? chosen : [],
          keyMode,
          endpoint: provider.localCapable ? endpoint : "",
          models: models
            .split("\n")
            .map((m) => m.trim())
            .filter(Boolean),
          defaultModel: defaultModel.trim(),
          // Kept as it is: this dialog does not change the redaction.
          redaction: policy.redaction,
          allowTenants,
          version: policy.version,
        },
      );
      if (saved.keysStopped > 0) setStopped(saved.keysStopped);
      else onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  if (stopped !== null)
    return (
      <Modal title="Keys Must Be Entered Again" onClose={onSaved}>
        <p>
          The address changed, so {stopped} stored{" "}
          {stopped === 1 ? "key no longer works" : "keys no longer work"}. They
          are never sent to the new address; their owners enter them again.
        </p>
        <div className="form-actions">
          <button type="button" className="primary" onClick={onSaved}>
            Done
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title={`${provider.title} Policy`} onClose={onClose} medium>
      <form onSubmit={(e) => void submit(e)}>
        {provider.localCapable && (
          <Field label="Address" required>
            <input
              type="url"
              value={endpoint}
              placeholder="http://ollama:11434/v1"
              required
              onChange={(e) => setEndpoint(e.target.value)}
            />
          </Field>
        )}
        {provider.localCapable && (
          <HelpTip doc="ai" section="Local and cloud">
            An address on your private network makes this provider local. Any
            other address is a cloud provider and follows Cloud Use. Changing
            the address stops every stored key until it is entered again.
          </HelpTip>
        )}
        <Field label="Cloud Use">
          <select
            value={cloudMode}
            onChange={(e) =>
              setCloudMode(e.target.value as ProviderPolicy["cloudMode"])
            }
          >
            {(["none", "all", "groups"] as const).map((m) => (
              <option key={m} value={m}>
                {cloudModeLabels[m]}
              </option>
            ))}
          </select>
        </Field>
        {cloudMode === "groups" && (
          <fieldset className="ai-groups">
            <legend>Groups</legend>
            {groups.length === 0 && (
              <p className="muted small">No groups exist yet.</p>
            )}
            {groups.map((g) => (
              <label key={g.id} className="check">
                <input
                  type="checkbox"
                  checked={chosen.includes(g.id)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked
                        ? [...chosen, g.id]
                        : chosen.filter((x) => x !== g.id),
                    )
                  }
                />
                {g.name}
              </label>
            ))}
          </fieldset>
        )}
        <Field label="Keys">
          <select
            value={keyMode}
            onChange={(e) => setKeyMode(e.target.value as KeyMode)}
          >
            {(Object.keys(keyModeLabels) as KeyMode[]).map((m) => (
              <option key={m} value={m}>
                {keyModeLabels[m]}
              </option>
            ))}
          </select>
        </Field>
        <p className="help-text small">{keyModeHelp[keyMode]}</p>
        <Field label="Allowed Models" hint="One per line; empty allows any.">
          <textarea
            rows={3}
            value={models}
            onChange={(e) => setModels(e.target.value)}
          />
        </Field>
        <Field label="Default Model">
          <input
            value={defaultModel}
            onChange={(e) => setDefaultModel(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={allowTenants}
            onChange={(e) => setAllowTenants(e.target.checked)}
          />
          Allow in Tenants
        </label>
        <p className="help-text small">
          With tenancy, tenants' Flows may use this provider as this policy
          allows it. Off by default; turning it on asks you to confirm who you
          are. Without tenants it changes nothing.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Policy
          </button>
        </div>
      </form>
    </Modal>
  );
}
