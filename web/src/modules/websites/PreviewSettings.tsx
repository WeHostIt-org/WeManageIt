import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { differs, SettingScope } from "../../components/SettingsSection";

type PreviewSettings = { domain: string; minutes: number };

// PreviewSettingsPanel sets where previews are served and how long they
// run. Previews are off until a preview domain is set.
export function PreviewSettingsPanel() {
  const [settings, setSettings] = useState<PreviewSettings | null>(null),
    [stored, setStored] = useState<PreviewSettings | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  const show = (x: PreviewSettings) => {
    setSettings(x);
    setStored(x);
  };
  useEffect(() => {
    api<PreviewSettings>("/websites/preview-settings")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    setBusy(true);
    try {
      show(
        await api<PreviewSettings>(
          "/websites/preview-settings",
          "PUT",
          settings,
        ),
      );
      setError("");
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!settings) return <ErrorBox error={error} />;
  const change = (next: Partial<PreviewSettings>) => {
    setSettings({ ...settings, ...next });
    setSaved(false);
  };
  const example = settings.domain
    ? `p-…${"."}${settings.domain}`
    : "p-….preview.example.com";
  return (
    <section className="panel ai-settings" aria-labelledby="preview-settings">
      <form onSubmit={save}>
        <div className="panel-heading">
          <h2 id="preview-settings">Previews</h2>
          {saved && <span className="muted small">Saved</span>}
        </div>
        <SettingScope scope="instance" changed={differs(settings, stored)} />

        <HelpTip doc="websites" section="Previews" className="muted small">
          Each preview gets its own address, such as <code>{example}</code>,
          apart from WeManageIt's, so a site's scripts can never act as someone
          signed in here. Point a wildcard DNS record and certificate for the
          domain at WeManageIt.
        </HelpTip>
        <p className="muted small">
          Leave the domain empty to turn previews off.
        </p>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Preview domain">
            <input
              className="mono"
              value={settings.domain}
              placeholder="preview.example.com"
              onChange={(e) => change({ domain: e.target.value })}
            />
          </Field>
          <Field
            label="Minutes a preview runs"
            keepHint
            hint="From 10 to 1440, counted from when it is ready."
          >
            <input
              type="number"
              min={10}
              max={1440}
              value={settings.minutes}
              onChange={(e) => change({ minutes: Number(e.target.value) })}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </section>
  );
}
