import { useEffect, useState, type FormEvent } from "react";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import type { useList } from "../../lib/liststate";
import {
  lines,
  parseReleases,
  releaseLines,
  type Overview,
  type Settings,
} from "./model";

// SettingsPanel holds what applies to every image.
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

const texts = (s: Settings) => ({
  hosts: s.publicHosts.join("\n"),
  hours: s.recheckHours,
  allow: s.allowLicences.join("\n"),
  deny: s.denyLicences.join("\n"),
  releases: releaseLines(s.releases),
  other: s.otherImages,
  starts: s.starts,
  limit: s.sbomLimitMib,
  perHour: s.sbomPerHour,
});

function Form({
  settings,
  onSaved,
}: {
  settings: Settings;
  onSaved: () => void;
}) {
  const [t, setTexts] = useState(texts(settings)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  useEffect(() => setTexts(texts(settings)), [settings.version]);
  const set = (p: Partial<typeof t>) => setTexts((x) => ({ ...x, ...p }));
  async function submit(e: FormEvent) {
    e.preventDefault();
    setSaved(false);
    const releases = parseReleases(t.releases);
    if (typeof releases === "string") {
      setError(releases);
      return;
    }
    setBusy(true);
    setError("");
    try {
      await api("/supply-chain/settings", "PUT", {
        publicHosts: lines(t.hosts),
        recheckHours: t.hours,
        allowLicences: lines(t.allow),
        denyLicences: lines(t.deny),
        releases,
        otherImages: t.other,
        starts: t.starts,
        sbomLimitMib: t.limit,
        sbomPerHour: t.perHour,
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
      <Field
        label="Images Without a Rule"
        hint="What happens when an image that no deployment rule covers is deployed. Every one is listed under Decisions once there is a rule."
      >
        <select
          value={t.other}
          onChange={(e) =>
            set({ other: e.target.value as Settings["otherImages"] })
          }
        >
          <option value="allow">Deploy</option>
          <option value="warn">Warn and Deploy</option>
          <option value="block">Block the Deployment</option>
        </select>
      </Field>
      <Field
        label="Containers That Start Outside a Deployment"
        hint="Started by hand, or back after a reboot, from an image the rules do not accept. Before you choose Stop, look under Rules at what it would stop now."
      >
        <select
          value={t.starts}
          onChange={(e) =>
            set({ starts: e.target.value as Settings["starts"] })
          }
        >
          <option value="allow">Do Not Check</option>
          <option value="warn">Report</option>
          <option value="stop">Stop the Container</option>
        </select>
      </Field>
      <Field
        label="Denied Licences"
        hint="One per line. * stands for anything. Denied wins over allowed."
      >
        <textarea
          className="mono"
          rows={4}
          placeholder="AGPL-*"
          value={t.deny}
          onChange={(e) => set({ deny: e.target.value })}
        />
      </Field>
      <Field
        label="Allowed Licences"
        hint="One per line. Leave empty to allow what is not denied."
      >
        <textarea
          className="mono"
          rows={4}
          placeholder="MIT"
          value={t.allow}
          onChange={(e) => set({ allow: e.target.value })}
        />
      </Field>
      <Field
        label="Operating Systems and When Their Updates End"
        hint="One per line, with the date last."
      >
        <textarea
          className="mono"
          rows={7}
          placeholder="debian 12 2028-06-30"
          value={t.releases}
          onChange={(e) => set({ releases: e.target.value })}
        />
      </Field>
      <Field label="Check Signatures Again Every (Hours)">
        <input
          type="number"
          min={1}
          max={720}
          value={t.hours}
          onChange={(e) => set({ hours: Number(e.target.value) })}
        />
      </Field>
      <Field
        label="Largest Component List (MiB)"
        hint="For lists that pipelines hand in, up to 64."
      >
        <input
          type="number"
          required
          min={1}
          max={64}
          value={t.limit}
          onChange={(e) => set({ limit: Number(e.target.value) })}
        />
      </Field>
      <Field
        label="Component Lists per Hour"
        hint="For each person or API key."
      >
        <input
          type="number"
          required
          min={1}
          max={10000}
          value={t.perHour}
          onChange={(e) => set({ perHour: Number(e.target.value) })}
        />
      </Field>
      <Field
        label="Public Registries"
        hint="One host per line. These are asked without an account; every other registry must be saved under Registries first."
      >
        <textarea
          className="mono"
          rows={6}
          value={t.hosts}
          onChange={(e) => set({ hosts: e.target.value })}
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
