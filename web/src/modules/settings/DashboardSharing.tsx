// Settings → Observability → Dashboard Sharing: whether dashboards may have
// public links, and whether they may be rendered as PNG or PDF through the
// Renderer add-on, and whether Core may fetch dashboards from grafana.com by
// ID. All are off until an administrator turns them on.
import { useEffect, useState, type FormEvent } from "react";
import { Share2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, LiveNotice } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { HelpTip } from "../../components/HelpTip";
import { useSettingsCard } from "./shell";

type Sharing = { publicDashboards: boolean; rendering: boolean };
type ObsSettings = {
  sharing?: Sharing;
  grafanaCom?: boolean;
  version: number;
} & Record<string, unknown>;
type RenderStatus = { installed: boolean; enabled: boolean; detail?: string };

const path = "/observe/settings";
const keys = ["api:/observe/settings", "api:/addons"];

export default function DashboardSharing() {
  const [saved, setSaved] = useState<Sharing | null>(null);
  const [form, setForm] = useState<Sharing>({
    publicDashboards: false,
    rendering: false,
  });
  const [grafanaCom, setGrafanaCom] = useState(false);
  const [savedGc, setSavedGc] = useState(false);
  const [renderer, setRenderer] = useState<RenderStatus | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const load = () =>
    Promise.all([
      api<ObsSettings>(path),
      api<RenderStatus>("/observe/render/status").catch(() => null),
    ]).then(([s, r]) => {
      const v = s.sharing ?? { publicDashboards: false, rendering: false };
      setSaved(v);
      setForm(v);
      setGrafanaCom(!!s.grafanaCom);
      setSavedGc(!!s.grafanaCom);
      setRenderer(r);
    });
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "dashboard-sharing",
    keys,
    load,
    !!saved &&
      (saved.publicDashboards !== form.publicDashboards ||
        saved.rendering !== form.rendering ||
        savedGc !== grafanaCom),
  );
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      // The settings are saved whole: send the rest as saved now.
      const now = await api<ObsSettings>(path);
      const out = await api<ObsSettings>(path, "PUT", {
        ...now,
        sharing: form,
        grafanaCom,
      });
      const v = out.sharing ?? form;
      setSaved(v);
      setForm(v);
      setSavedGc(!!out.grafanaCom);
      setGrafanaCom(!!out.grafanaCom);
      if (live.stale) await live.reload();
      setNotice("Saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel" aria-label="Dashboard Sharing">
      <h3>
        <Share2 size={20} aria-hidden="true" />
        Dashboard Sharing
      </h3>
      <HelpTip doc="settings.dashboard-sharing" className="help-text">
        Public links show a dashboard, read-only, to anyone with the link,
        without signing in. Rendering turns a dashboard or panel into a PNG or
        PDF file. Core can also fetch dashboards from grafana.com by ID.
      </HelpTip>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {saved ? (
        <form onSubmit={submit}>
          <label className="check">
            <input
              type="checkbox"
              checked={form.publicDashboards}
              onChange={(e) =>
                setForm({ ...form, publicDashboards: e.target.checked })
              }
            />{" "}
            Allow public dashboards
          </label>
          <p className="help-text">
            A dashboard's administrators can then make public links from its
            Share menu. Turning this off stops every public link at once;
            turning it on again brings back those not revoked or expired.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={form.rendering}
              onChange={(e) =>
                setForm({ ...form, rendering: e.target.checked })
              }
            />{" "}
            Allow PNG and PDF rendering
          </label>
          <p className="help-text">
            {renderer?.installed
              ? "The Renderer add-on is installed."
              : "Rendering needs the Renderer add-on: install it from Add-ons."}{" "}
            It can read only this Core, as the person who asks for the file.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={grafanaCom}
              onChange={(e) => setGrafanaCom(e.target.checked)}
            />{" "}
            Allow importing dashboards from grafana.com
          </label>
          <p className="help-text">
            Manage Dashboards, Import then takes a grafana.com dashboard ID, and
            Core downloads it from grafana.com. Off, people paste the JSON.
          </p>
          <div className="button-row">
            <button type="submit" disabled={busy}>
              Save
            </button>
          </div>
        </form>
      ) : (
        !error && <LoadingPlaceholder label="Loading…" kind="card" />
      )}
    </section>
  );
}
