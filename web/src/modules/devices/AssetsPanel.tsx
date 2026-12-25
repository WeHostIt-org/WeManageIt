import { useState } from "react";
import { Download } from "lucide-react";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { Badge, Empty, TableWrap } from "../../components/ui";
import { useList } from "../../lib/liststate";
import { assetHash } from "../inventory/types";
import { assetsCSV, day, warranties, type Asset, type Assets } from "./model";

// AssetsPanel is the lifecycle report: what Inventory records about buying,
// covering and retiring each device. It is edited there.
export default function AssetsPanel() {
  const read = useList<Assets>("/devices/assets", {
    isEmpty: (d) => d.items.length === 0,
  });
  const [show, setShow] = useState("all");
  const items = read.data?.items ?? [];
  const list = items.filter((a) => show === "all" || a.warranty === show);
  function save() {
    const url = URL.createObjectURL(
      new Blob([assetsCSV(list)], { type: "text/csv" }),
    );
    const a = document.createElement("a");
    a.href = url;
    a.download = "devices.csv";
    a.click();
    URL.revokeObjectURL(url);
  }
  return (
    <section className="panel" aria-label="Lifecycle">
      <div className="panel-heading">
        <h2>Lifecycle</h2>
        {list.length > 0 && (
          <button onClick={save}>
            <Download size={16} aria-hidden="true" />
            Download CSV
          </button>
        )}
      </div>
      <HelpTip doc="devices" section="Lifecycle">
        Owner, purchase, warranty, notes, documents and tickets are written down
        on the device's page in Inventory.
      </HelpTip>
      <ListState
        read={read}
        loading="Loading the report"
        empty={
          <Empty title="No Devices Yet">
            Devices show here once they are enrolled.
          </Empty>
        }
      >
        <div className="toolbar">
          <select
            aria-label="Show warranties"
            value={show}
            onChange={(e) => setShow(e.target.value)}
          >
            <option value="all">All Devices</option>
            <option value="ending">
              Warranty Ends in {read.data?.warrantyDays} Days
            </option>
            <option value="ended">Warranty Ended</option>
            <option value="covered">Covered</option>
            <option value="unknown">No Warranty Recorded</option>
          </select>
        </div>
        {list.length ? (
          <TableWrap>
            <table aria-label="Lifecycle">
              <thead>
                <tr>
                  <th>DEVICE</th>
                  <th>OWNER</th>
                  <th>STATUS</th>
                  <th>PURCHASED</th>
                  <th>WARRANTY</th>
                  <th>COST CENTRE</th>
                  <th>INVENTORY</th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => (
                  <Row key={a.deviceId} a={a} />
                ))}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty title="No Matching Devices">
            No device has a warranty like that.
          </Empty>
        )}
      </ListState>
    </section>
  );
}

const none = <span className="muted">Not recorded</span>;

function Row({ a }: { a: Asset }) {
  const w = warranties[a.warranty];
  return (
    <tr>
      <td>
        <strong>{a.device}</strong>
        {a.assetTag && <small>Tag {a.assetTag}</small>}
      </td>
      <td>{a.owner || a.user || none}</td>
      <td>
        {a.lifecycle
          ? a.lifecycle[0].toUpperCase() +
            a.lifecycle.slice(1).replace("-", " ")
          : none}
      </td>
      <td>
        {a.purchaseDate ? day(a.purchaseDate) : none}
        {a.cost !== null && (
          <small>
            {a.cost.toFixed(2)} {a.currency}
            {a.supplier && `, ${a.supplier}`}
          </small>
        )}
      </td>
      <td>
        <Badge tone={w.tone}>{w.label}</Badge>
        {a.warrantyEnd && <small>{day(a.warrantyEnd)}</small>}
      </td>
      <td>{a.costCentre || none}</td>
      <td>
        {a.assetId ? (
          <a href={assetHash(a.assetId)} aria-label={"Open " + a.device}>
            Open
            {a.links > 0 && `, ${a.links} ${a.links === 1 ? "link" : "links"}`}
          </a>
        ) : (
          <span className="muted">Not collected yet</span>
        )}
      </td>
    </tr>
  );
}
