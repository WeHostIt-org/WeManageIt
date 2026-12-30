import { useEffect, useState, type FormEvent } from "react";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import type { useList } from "../../lib/liststate";
import type { Overview, Settings } from "./model";

// SettingsPanel holds what applies to every source.
export default function SettingsPanel({
  read,
  onSaved,
}: {
  read: ReturnType<typeof useList<Overview>>;
  onSaved: () => void;
}) {
  return (
    <ListState
      read={read}
      loading="Loading settings"
      empty={null}
      status={false}
    >
      {read.data && <Form settings={read.data.settings} onSaved={onSaved} />}
    </ListState>
  );
}

function Form({
  settings,
  onSaved,
}: {
  settings: Settings;
  onSaved: () => void;
}) {
  const [enabled, setEnabled] = useState(settings.enabled),
    [notify, setNotify] = useState(settings.notify),
    [releaseNotes, setReleaseNotes] = useState(settings.releaseNotes),
    [hosts, setHosts] = useState(settings.publicHosts.join("\n")),
    [refresh, setRefresh] = useState(settings.refreshMinutes),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  useEffect(() => {
    setEnabled(settings.enabled);
    setNotify(settings.notify);
    setReleaseNotes(settings.releaseNotes);
    setHosts(settings.publicHosts.join("\n"));
    setRefresh(settings.refreshMinutes);
  }, [settings.version]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      await api("/update-bot/settings", "PUT", {
        enabled,
        notify,
        releaseNotes,
        refreshMinutes: refresh,
        publicHosts: hosts
          .split(/[\s,]+/)
          .map((h) => h.trim())
          .filter(Boolean),
        version: settings.version,
      });
      setSaved(true);
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="panel update-settings" onSubmit={submit}>
      <h2>Settings</h2>
      <ErrorBox error={error} />
      {saved && (
        <div className="success" role="status">
          Settings saved.
        </div>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
        />
        Scan sources on their schedules
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={notify}
          onChange={(e) => setNotify(e.target.checked)}
        />
        Notify about new, applied and failed proposals
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={releaseNotes}
          onChange={(e) => setReleaseNotes(e.target.checked)}
        />
        Read release notes from GitHub, GitLab.com and Codeberg
      </label>
      <Field
        label="Read Open Requests Every (Minutes)"
        hint="How often checks and merges are read at the Git provider. One that does not answer is asked less often."
      >
        <input
          type="number"
          min={1}
          max={1440}
          value={refresh}
          onChange={(e) => setRefresh(Number(e.target.value))}
        />
      </Field>
      <Field
        label="Public Registries"
        hint="One host per line. These are asked without an account; every other registry must be saved under Registries first."
      >
        <textarea
          className="mono"
          rows={9}
          value={hosts}
          onChange={(e) => setHosts(e.target.value)}
        />
      </Field>
      <div className="button-row">
        <button className="primary" type="submit" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}
