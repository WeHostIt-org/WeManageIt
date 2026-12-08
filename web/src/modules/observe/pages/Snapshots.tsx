import { LoadingPlaceholder } from "../../../components/Skeleton";
// Snapshots (#observe/snapshots, #observe/snapshot/<key>[?csv=<panelId>]):
// dashboards frozen with the data their panels showed, readable by any
// signed-in person with the link. The list shows yours (all, for
// administrators); a link opens one and draws its panels from the stored
// frames.
import { useEffect, useState } from "react";
import { api, message, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Ago, Panel, ResourceHeader } from "../../../components/workspace";
import { download, hashParams, toCSV, type Frame } from "./api";
import { useLoad, Viz } from "./common";
import { HelpTip } from "../../../components/HelpTip";

type Snapshot = {
  id: string;
  name: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
};
type PanelDef = {
  id: string;
  type: string;
  title: string;
  options?: unknown;
  fieldConfig?: unknown;
};
type Opened = {
  snapshot: Snapshot;
  dashboard: Record<string, unknown>;
  panels: Record<string, Frame[]>;
};

const keyFromLocation = () => {
  const m = /^#observe\/snapshot\/([^?/]+)/.exec(location.hash);
  return m ? decodeURIComponent(m[1]) : "";
};

// panelDefs reads the panels of a stored dashboard: WeManageIt widgets or
// Grafana panels.
function panelDefs(d: Record<string, unknown>, ids: string[]): PanelDef[] {
  const out: PanelDef[] = [];
  const widgets =
    (d.widgets as
      | {
          id: string;
          type: string;
          title?: string;
          config?: Record<string, unknown>;
        }[]
      | undefined) ?? [];
  const panels =
    (d.panels as
      | {
          id: string | number;
          type: string;
          title?: string;
          options?: unknown;
          fieldConfig?: unknown;
        }[]
      | undefined) ?? [];
  for (const id of ids) {
    const w = widgets.find((x) => x.id === id);
    const p = panels.find((x) => String(x.id) === id);
    if (w)
      out.push({
        id,
        type: w.type,
        title: w.title ?? id,
        options: w.config?.options,
        fieldConfig: w.config?.fieldConfig,
      });
    else if (p)
      out.push({
        id,
        type: p.type,
        title: p.title ?? id,
        options: p.options,
        fieldConfig: p.fieldConfig,
      });
    else out.push({ id, type: "table", title: id });
  }
  return out;
}

export default function Snapshots({ user }: { user: User }) {
  const [key, setKey] = useState(keyFromLocation);
  useEffect(() => {
    const follow = () => setKey(keyFromLocation());
    window.addEventListener("hashchange", follow);
    window.addEventListener("popstate", follow);
    return () => {
      window.removeEventListener("hashchange", follow);
      window.removeEventListener("popstate", follow);
    };
  }, []);
  return key ? (
    <SnapshotView
      key={key}
      snapKey={key}
      onBack={() => (location.hash = "#observe/snapshots")}
    />
  ) : (
    <SnapshotList admin={user.role === "admin"} />
  );
}

function SnapshotList({ admin }: { admin: boolean }) {
  const list = useLoad(() => api<Snapshot[]>("/observe/snapshots"), [], {
    keys: ["api:/observe/snapshots"],
  });
  const [link, setLink] = useState("");
  const [error, setError] = useState("");
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Snapshots" }]}
        title="Snapshots"
        meta={
          admin
            ? "Every snapshot that has not expired"
            : "Snapshots you made that have not expired"
        }
      />
      <ErrorBox error={error || list.error} />
      <form
        className="ox-options"
        onSubmit={(e) => {
          e.preventDefault();
          const m = /snapshot\/([^?/#\s]+)/.exec(link);
          const k = m ? m[1] : link.trim();
          if (k) location.hash = "#observe/snapshot/" + encodeURIComponent(k);
        }}
      >
        <label className="ox-wide">
          Open a snapshot link
          <input
            value={link}
            onChange={(e) => setLink(e.target.value)}
            placeholder="Paste the link or key"
          />
        </label>
        <button type="submit">Open</button>
      </form>
      <HelpTip doc="observe" className="muted ox-small">
        Snapshot keys are stored only as a digest, so a snapshot opens from the
        link it was shared with.
      </HelpTip>
      {list.data && list.data.length === 0 && (
        <Empty title="No Snapshots">
          Share a dashboard's snapshot from its Share menu.
        </Empty>
      )}
      {list.data && list.data.length > 0 && (
        <Panel title="Snapshots" meta={String(list.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Snapshots"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Created</th>
                  <th scope="col">Expires</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.data.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <span className="ox-detail">by {s.createdBy}</span>
                    </th>
                    <td>
                      <Ago at={s.createdAt} />
                    </td>
                    <td>
                      <Ago at={s.expiresAt} />
                    </td>
                    <td>
                      <button
                        type="button"
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: `Delete Snapshot “${s.name}”?`,
                              body: "Its link stops working.",
                              confirmLabel: "Delete Snapshot",
                              danger: true,
                            })
                          )
                            api(`/observe/snapshots/${s.id}`, "DELETE")
                              .then(() => list.reload())
                              .catch((e) => setError(message(e)));
                        }}
                      >
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </div>
  );
}

function SnapshotView({
  snapKey,
  onBack,
}: {
  snapKey: string;
  onBack: () => void;
}) {
  const [data, setData] = useState<Opened | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<Opened>(`/observe/snapshots/${encodeURIComponent(snapKey)}`)
      .then((d) => {
        setData(d);
        // ?csv=<panelId> downloads that panel's data.
        const csv = hashParams().get("csv");
        const frames = csv ? d.panels?.[csv] : undefined;
        if (csv && frames?.length)
          download(
            `${d.snapshot.name}-${csv}.csv`,
            frames.map(toCSV).join("\n\n"),
          );
        else if (csv) setError(`The snapshot has no panel ${csv}.`);
      })
      .catch((e) => setError(message(e)));
  }, [snapKey]);
  // A snapshot never changes, but it can be deleted or expire while open.
  useLive(["api:/observe/snapshots"], () =>
    api<Opened>(`/observe/snapshots/${encodeURIComponent(snapKey)}`)
      .then(() => setError(""))
      .catch((e) => setError(message(e))),
  );
  const panels = data
    ? panelDefs(data.dashboard ?? {}, Object.keys(data.panels ?? {}))
    : [];
  const range = (() => {
    const all = Object.values(data?.panels ?? {})
      .flat()
      .flatMap((f) =>
        f.fields
          .filter((x) => x.type === "time")
          .flatMap((x) => x.values as number[]),
      );
    const nums = all.filter((v) => typeof v === "number");
    return nums.length
      ? { from: Math.min(...nums), to: Math.max(...nums) }
      : { from: Date.now() - 3600_000, to: Date.now() };
  })();
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[
          { label: "Observe" },
          { label: "Snapshots", onClick: onBack },
          { label: data?.snapshot.name ?? "Snapshot" },
        ]}
        title={data?.snapshot.name ?? "Snapshot"}
        kind="Snapshot"
        meta={
          data ? (
            <>
              By {data.snapshot.createdBy} ·{" "}
              <Ago at={data.snapshot.createdAt} prefix="taken " /> ·{" "}
              <Ago at={data.snapshot.expiresAt} prefix="expires " />
            </>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {!data && !error && (
        <LoadingPlaceholder label="Opening the snapshot…" kind="detail" />
      )}
      {data && (
        <p className="ox-note" role="note">
          This snapshot holds data as it was when taken.
          <HelpTip as="span" doc="observe">
            {" "}
            Everyone signed in with the link sees the same data.
          </HelpTip>
        </p>
      )}
      <div className="ox-snapshot-grid">
        {panels.map((p) => (
          <Panel
            key={p.id}
            title={p.title}
            action={
              <button
                type="button"
                onClick={() =>
                  download(
                    `${data!.snapshot.name}-${p.id}.csv`,
                    (data!.panels[p.id] ?? []).map(toCSV).join("\n\n"),
                  )
                }
              >
                Download CSV
              </button>
            }
          >
            <Viz
              type={p.type}
              title={p.title}
              frames={data!.panels[p.id] ?? []}
              range={range}
              height={
                p.type.includes("logs") || p.type.includes("traces") ? 420 : 260
              }
              options={p.options}
              fieldConfig={p.fieldConfig}
            />
          </Panel>
        ))}
      </div>
    </div>
  );
}
