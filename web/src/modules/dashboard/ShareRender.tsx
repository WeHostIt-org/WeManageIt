// Share → Image or PDF (docs/DASHBOARDS.md#images-and-pdf): the dashboard,
// or one panel, drawn by the Renderer add-on as a PNG or PDF, as you, with
// the current variables.
import { useEffect, useState } from "react";
import { Download } from "lucide-react";
import { api, message } from "../../lib/api";
import { Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { rangeLabel } from "../../public-dashboard/PublicDashboard";
import type { Dashboard } from "./model";

type Status = { installed: boolean; enabled: boolean };

const sizes: [string, number, number][] = [
  ["Wide (1600 × 900)", 1600, 900],
  ["Full HD (1920 × 1080)", 1920, 1080],
  ["Tall (1200 × 1800)", 1200, 1800],
  ["Panel (800 × 450)", 800, 450],
  ["A4 landscape (1123 × 794)", 1123, 794],
];
const ranges = [900, 3600, 21600, 86400, 604800, 2592000];

function varsFrom(link: string): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  try {
    const q = new URL(link).hash.split("?")[1] ?? "";
    for (const [k, v] of new URLSearchParams(q))
      if (k.startsWith("var-")) (out[k.slice(4)] ??= []).push(v);
  } catch {
    // A link without variables.
  }
  return out;
}

export function RenderTab({
  board,
  link,
  panelId,
}: {
  board: Dashboard;
  link: string;
  panelId?: string;
}) {
  const [status, setStatus] = useState<Status | null>(null);
  const [format, setFormat] = useState<"png" | "pdf">("png");
  const [size, setSize] = useState(panelId ? 3 : 0);
  const [range, setRange] = useState(21600);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");
  useEffect(() => {
    api<Status>("/observe/render/status")
      .then(setStatus)
      .catch((e) => setError(message(e)));
  }, []);
  async function draw() {
    setBusy(true);
    setError("");
    setDone("");
    try {
      const [, w, h] = sizes[size];
      const res = await fetch("/api/observe/render", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify({
          dashboardId: board.id,
          panelId: panelId ?? "",
          format,
          width: w,
          height: h,
          rangeSeconds: range,
          vars: varsFrom(link),
        }),
      });
      if (!res.ok) {
        const d = await res.json().catch(() => ({}));
        throw new Error(
          (d as { error?: string }).error ?? "The file could not be drawn",
        );
      }
      const blob = await res.blob();
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = `${board.slug || "dashboard"}${panelId ? "-" + panelId : ""}.${format}`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
      setDone("Downloaded.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const ready = !!status?.enabled && !!status?.installed;
  return (
    <div className="dg-share">
      <HelpTip doc="dashboard" className="help-text">
        The Renderer add-on draws {panelId ? "this panel" : "the dashboard"} as
        you see it, with the current variables. Panels with custom code and
        Action buttons are left out.
      </HelpTip>
      {status && !status.enabled && (
        <p className="dg-note" role="note">
          Rendering is turned off on this instance. An administrator can turn it
          on in Settings, Observability, Dashboard Sharing.
        </p>
      )}
      {status?.enabled && !status.installed && (
        <p className="dg-note" role="note">
          Rendering needs the Renderer add-on, installed and running. An
          administrator can install it from Add-ons.
        </p>
      )}
      {ready && (
        <form
          className="dg-form-grid"
          onSubmit={(e) => {
            e.preventDefault();
            void draw();
          }}
        >
          <Field label="Format">
            <select
              value={format}
              onChange={(e) => setFormat(e.target.value as "png" | "pdf")}
            >
              <option value="png">PNG image</option>
              <option value="pdf">PDF file</option>
            </select>
          </Field>
          <Field label="Size">
            <select
              value={size}
              onChange={(e) => setSize(Number(e.target.value))}
            >
              {sizes.map(([label], i) => (
                <option key={label} value={i}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Time Range">
            <select
              value={range}
              onChange={(e) => setRange(Number(e.target.value))}
            >
              {ranges.map((r) => (
                <option key={r} value={r}>
                  {rangeLabel(r)}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button type="submit" className="primary" disabled={busy}>
              <Download size={15} aria-hidden="true" />{" "}
              {busy ? "Drawing…" : `Download ${format.toUpperCase()}`}
            </button>
          </div>
        </form>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p role="status" className="dg-note">
        {done}
      </p>
    </div>
  );
}
