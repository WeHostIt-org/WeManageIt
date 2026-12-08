import { useEffect, useState } from "react";
import { Download, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, SectionTitle, TableWrap } from "../../components/ui";
import { assetHash, type AssetDetail, type InventoryPage } from "./types";
import { download, lifecycles, useKinds } from "./shared";
import { ImportDialog } from "./Inventory";
import { CellLine, CellStack } from "../../components/StackedCell";

type Row = {
  id: string;
  name: string;
  kind: string;
  attrs: AssetDetail["attributes"];
};

// Hardware is the asset manager's view (§10.5): servers, plugin hardware
// and manual hardware with lifecycle and warranty, soonest warranty end
// first.
export default function Hardware() {
  const kinds = useKinds();
  const [rows, setRows] = useState<Row[] | null>(null),
    [lifecycle, setLifecycle] = useState(""),
    [importing, setImporting] = useState(false),
    [error, setError] = useState("");
  async function load() {
    if (!kinds) return;
    try {
      const hw = kinds.kinds.filter((k) => k.hardware).map((k) => k.kind);
      const p = new URLSearchParams({ limit: "500" });
      hw.forEach((k) => p.append("kind", k));
      if (lifecycle) p.set("lifecycle", lifecycle);
      const page = await api<InventoryPage>("/inventory/assets?" + p);
      const details = await Promise.all(
        page.items.map((i) =>
          api<AssetDetail>(
            "/inventory/assets/" + encodeURIComponent(i.id),
          ).catch(() => null),
        ),
      );
      const out = details
        .filter((d): d is AssetDetail => !!d)
        .map((d) => ({
          id: d.id,
          name: d.name,
          kind: d.kind,
          attrs: d.attributes,
        }));
      out.sort((a, b) =>
        (a.attrs.warrantyEnd || "9999").localeCompare(
          b.attrs.warrantyEnd || "9999",
        ),
      );
      setRows(out);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [kinds, lifecycle]);
  const soon = new Date(Date.now() + 90 * 86400000).toISOString().slice(0, 10);
  const today = new Date().toISOString().slice(0, 10);
  return (
    <>
      <SectionTitle
        helpDoc="inventory"
        eyebrow="INFRASTRUCTURE"
        title="Hardware"
        description="Servers and equipment with their lifecycle, warranty and location."
        action={
          <span className="inv-actions">
            <button onClick={() => setImporting(true)}>
              <Upload size={16} /> Import CSV
            </button>
            <button
              onClick={() =>
                download(
                  "/inventory/export?format=csv&kind=hardware&kind=server",
                  "hardware.csv",
                ).catch((e) => setError(message(e)))
              }
            >
              <Download size={16} /> Export CSV
            </button>
          </span>
        }
      />
      <div className="toolbar">
        <select
          aria-label="Lifecycle"
          value={lifecycle}
          onChange={(e) => setLifecycle(e.target.value)}
        >
          <option value="">Any lifecycle</option>
          {lifecycles.map((l) => (
            <option key={l}>{l}</option>
          ))}
        </select>
      </div>
      <ErrorBox error={error} />
      {rows && rows.length === 0 ? (
        <Empty
          title="No Hardware Yet"
          action={
            lifecycle ? (
              <button type="button" onClick={() => setLifecycle("")}>
                Clear Filters
              </button>
            ) : (
              <button type="button" onClick={() => setImporting(true)}>
                Import CSV
              </button>
            )
          }
        >
          No equipment recorded yet.
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Hardware">
            <thead>
              <tr>
                <th>NAME</th>
                <th>MODEL</th>
                <th>SERIAL</th>
                <th>SITE / RACK</th>
                <th>LIFECYCLE</th>
              </tr>
            </thead>
            <tbody>
              {rows?.map((r) => {
                const w = r.attrs.warrantyEnd;
                const state = !w
                  ? ""
                  : w < today
                    ? "bad"
                    : w <= soon
                      ? "warn"
                      : "";
                return (
                  <tr key={r.id}>
                    <td>
                      <CellStack
                        primary={<a href={assetHash(r.id)}>{r.name}</a>}
                        lines={[
                          {
                            label: "Kind",
                            value: kinds?.kinds.find((k) => k.kind === r.kind)
                              ?.label,
                          },
                        ]}
                      />
                    </td>
                    <td>
                      <CellStack
                        primary={r.attrs.model || "—"}
                        lines={[
                          {
                            label: "Manufacturer",
                            value: r.attrs.manufacturer,
                          },
                        ]}
                      />
                    </td>
                    <td>
                      <CellStack
                        primary={
                          <span className="mono">{r.attrs.serial || "—"}</span>
                        }
                        lines={[
                          { label: "Asset tag", value: r.attrs.assetTag },
                        ]}
                      />
                    </td>
                    <td>
                      {[
                        r.attrs.site,
                        r.attrs.rack,
                        r.attrs.rackUnit ? "U" + r.attrs.rackUnit : "",
                      ]
                        .filter(Boolean)
                        .join(" / ") || "—"}
                    </td>
                    <td>
                      <span className="cell-stack">
                        <span>{r.attrs.lifecycle || "—"}</span>
                        {w && (
                          <CellLine label="">
                            <span
                              className={state ? "inv-health " + state : ""}
                            >
                              Warranty ends {w}
                              {state === "bad"
                                ? " · ended"
                                : state === "warn"
                                  ? " · within 90 days"
                                  : ""}
                            </span>
                          </CellLine>
                        )}
                        {r.attrs.endOfLife && (
                          <CellLine label="">
                            End of life {r.attrs.endOfLife}
                          </CellLine>
                        )}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onDone={() => void load()}
        />
      )}
    </>
  );
}
