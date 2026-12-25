import { useEffect, useState, type FormEvent } from "react";
import { ErrorBox, Field } from "../../components/ui";
import { Ago, Panel, ResourceHeader } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { loadPolicy, readPolicy, type Policy } from "./model";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

// EmbedPolicy is where administrators decide what people may embed.
export default function EmbedPolicy() {
  const [policy, setPolicy] = useState<Policy | null>(null);
  const [hosts, setHosts] = useState("");
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const show = (p: Policy) => {
    setPolicy(p);
    setHosts(p.allowedHosts.join("\n"));
  };
  useEffect(() => {
    loadPolicy()
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  if (!policy)
    return (
      <div className="workspace-page wv-page">
        <ErrorBox error={error} />
      </div>
    );
  const set = (patch: Partial<Policy>) => {
    setSaved(false);
    setPolicy({ ...policy, ...patch });
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!policy) return;
    setBusy(true);
    setError("");
    try {
      show(
        readPolicy(
          await api<unknown>("/web-views/settings", "PUT", {
            ...policy,
            allowedHosts: hosts.split(/[\s,]+/).filter(Boolean),
          }),
        ),
      );
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="workspace-page wv-page">
      <ResourceHeader
        title="Embed Policy"
        meta={<Ago at={policy.updatedAt} prefix="Changed " />}
      />
      <ErrorBox error={error} />
      <Panel title="What People May Embed">
        <form className="wv-policy" onSubmit={save}>
          <SettingScope
            scope="instance"
            value={[policy, hosts]}
            version={policy.version}
          />

          <Field
            helpDoc="webviews"
            label="Who may embed any address"
            hint="Everyone else may embed only the allowed hosts, your Servers' addresses and WeManageIt's."
          >
            <select
              value={policy.anyUrlRole}
              onChange={(e) =>
                set({ anyUrlRole: e.target.value as Policy["anyUrlRole"] })
              }
            >
              <option value="viewer">Everyone</option>
              <option value="operator">Operators and administrators</option>
              <option value="admin">Administrators only</option>
            </select>
          </Field>
          <Field
            label="Allowed hosts"
            keepHint
            hint="One per line, such as status.example.com or *.example.com."
          >
            <textarea
              rows={5}
              value={hosts}
              spellCheck={false}
              onChange={(e) => {
                setSaved(false);
                setHosts(e.target.value);
              }}
            />
          </Field>
          <label className="wv-check wv-policy-check">
            <input
              type="checkbox"
              checked={policy.allowHttp}
              onChange={(e) => set({ allowHttp: e.target.checked })}
            />
            <span>
              <strong>Allow plain http:// addresses</strong>
              <HelpTip as="small" doc="webviews">
                When WeManageIt uses https://, browsers open http:// pages in
                their own tab.
              </HelpTip>
            </span>
          </label>
          <label className="wv-check wv-policy-check">
            <input
              type="checkbox"
              checked={policy.probe}
              onChange={(e) => set({ probe: e.target.checked })}
            />
            <span>
              <strong>Let WeManageIt check pages</strong>
              <HelpTip as="small" doc="webviews">
                WeManageIt fetches each added page to read its title and icon
                and see whether it can be framed. It never connects to loopback,
                link-local or cloud metadata addresses.
              </HelpTip>
            </span>
          </label>
          <HelpTip doc="webviews" className="wv-quiet">
            Pages already on boards show as blocked until the policy allows them
            again.
          </HelpTip>
          <div className="form-actions">
            <span className="wv-quiet" role="status">
              {saved ? "Saved" : ""}
            </span>
            <button type="submit" className="primary" disabled={busy}>
              {busy ? "Saving…" : "Save Policy"}
            </button>
          </div>
        </form>
      </Panel>
    </div>
  );
}
