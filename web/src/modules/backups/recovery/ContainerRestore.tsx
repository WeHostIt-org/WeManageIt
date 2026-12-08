// Container restores: where the container goes, and the review of what the
// server's agent found it would do there.
import type { Environment } from "../../../lib/api";
import { Field } from "../../../components/ui";
import { Status, bytes } from "../../../components/workspace";
import type { ContainerPlan, RecoveryItem } from "./types";
import { HelpTip } from "../../../components/HelpTip";

export type ContainerTarget = {
  environmentId: string;
  mode: "alongside" | "replace";
  name: string;
  bindRoot: string;
  dropPorts: boolean;
  start: boolean;
};

export const containerTargetFor = (
  item: RecoveryItem,
  servers: Environment[],
): ContainerTarget => ({
  environmentId: servers.find((s) => s.name === item.host)?.id ?? "",
  mode: "alongside",
  name: item.name + "-restored",
  bindRoot: "/srv/restored/" + item.name,
  dropPorts: true,
  start: true,
});

export function ContainerTargetFields({
  item,
  servers,
  value,
  onChange,
}: {
  item: RecoveryItem;
  servers: Environment[];
  value: ContainerTarget;
  onChange: (patch: Partial<ContainerTarget>) => void;
}) {
  const original = servers.find((s) => s.name === item.host);
  const sameServer = value.environmentId === original?.id;
  return (
    <div className="rc-target">
      <fieldset className="rc-choices">
        <legend>How</legend>
        <label className="rc-choice">
          <input
            type="radio"
            name="container-mode"
            checked={value.mode === "alongside"}
            onChange={() =>
              onChange({
                mode: "alongside",
                name: item.name + "-restored",
                dropPorts: true,
              })
            }
          />
          <span>
            <strong>Alongside, as a copy</strong>
            <HelpTip as="small" doc="backups.recovery">
              A new container with new volumes. The original keeps running
              untouched.
            </HelpTip>
          </span>
        </label>
        <label className={"rc-choice" + (original ? "" : " disabled")}>
          <input
            type="radio"
            name="container-mode"
            disabled={!original}
            checked={value.mode === "replace"}
            onChange={() =>
              onChange({
                mode: "replace",
                name: item.name,
                environmentId: original?.id ?? "",
                dropPorts: false,
              })
            }
          />
          <span>
            <strong>In place of {item.name}</strong>
            <small>
              {original
                ? `Stops ${item.name} on ${item.host} and renames it, keeping it, then creates the restored container under its name with the recovered data.`
                : `${item.host} is no longer a Server here; restore alongside on another one.`}
            </small>
          </span>
        </label>
      </fieldset>
      <div className="form-grid">
        <Field
          helpDoc="backups.recovery"
          label="Server"
          hint={
            value.mode === "replace"
              ? "Replacing happens on the Server it ran on."
              : sameServer
                ? `${item.host} made this backup.`
                : `A different Server from ${item.host}: the volumes and data are recreated there.`
          }
        >
          <select
            value={value.environmentId}
            disabled={value.mode === "replace"}
            onChange={(e) => onChange({ environmentId: e.target.value })}
            required
          >
            <option value="" disabled>
              Choose a Server
            </option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
                {s.name === item.host ? " (original)" : ""}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Container name">
          <input
            className="mono"
            value={value.name}
            disabled={value.mode === "replace"}
            onChange={(e) => onChange({ name: e.target.value })}
            required
          />
        </Field>
        <Field
          label="Bind mounts' data into"
          keepHint
          hint="Empty or new directory on the Server. Original bind paths are never overwritten."
        >
          <input
            className="mono"
            value={value.bindRoot}
            onChange={(e) => onChange({ bindRoot: e.target.value })}
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={value.dropPorts}
          onChange={(e) => onChange({ dropPorts: e.target.checked })}
        />
        Leave published ports out (a copy beside the original would collide)
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={value.start}
          onChange={(e) => onChange({ start: e.target.checked })}
        />
        Start it once restored
      </label>
    </div>
  );
}

const imageWords = {
  present: "Already on the Server",
  load: "Loaded from the image saved with the backup",
  pull: "Pulled",
};

// ContainerReview lays out a container plan: what it creates, what stands in
// its way, and what to know.
export function ContainerReview({
  plan,
  server,
}: {
  plan: ContainerPlan;
  server: string;
}) {
  return (
    <div className="rc-review">
      <p className="rc-lede">
        {plan.mode === "replace" ? (
          <>
            Stops <strong>{plan.name}</strong> on {server}, renames it{" "}
            <span className="mono">{plan.replaces}</span> and keeps it, then
            creates <strong>{plan.name}</strong> from the backup.
          </>
        ) : (
          <>
            Creates <strong>{plan.name}</strong> on {server} with new volumes;
            nothing that exists is changed.
          </>
        )}{" "}
        It restores {plan.files.toLocaleString()} files, {bytes(plan.bytes)}.
      </p>
      {plan.conflicts.length > 0 && (
        <ul className="rc-issues" aria-label="Conflicts">
          {plan.conflicts.map((c) => (
            <li key={c}>
              <Status tone="bad">{c}</Status>
            </li>
          ))}
        </ul>
      )}
      {plan.warnings.length > 0 && (
        <ul className="rc-issues" aria-label="Notes">
          {plan.warnings.map((c) => (
            <li key={c}>
              <Status tone="warn">{c}</Status>
            </li>
          ))}
        </ul>
      )}
      <div
        className="table-scroll rc-table"
        tabIndex={0}
        aria-label="What the restore writes"
      >
        <table>
          <thead>
            <tr>
              <th scope="col">Part</th>
              <th scope="col">From the backup</th>
              <th scope="col">On {server}</th>
              <th scope="col">Size</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">Image</th>
              <td className="mono">{plan.image.ref}</td>
              <td>
                {imageWords[plan.image.action]}
                {plan.image.pull && (
                  <small className="row-detail mono">{plan.image.pull}</small>
                )}
              </td>
              <td>—</td>
            </tr>
            {plan.volumes.map((v) => (
              <tr key={v.original}>
                <th scope="row">
                  Volume
                  <small className="row-detail mono">{v.destination}</small>
                </th>
                <td className="mono">{v.original}</td>
                <td>
                  New volume <span className="mono">{v.name}</span>
                </td>
                <td>
                  {bytes(v.bytes)}
                  <small className="row-detail">
                    {v.files.toLocaleString()} files
                  </small>
                </td>
              </tr>
            ))}
            {plan.binds.map((b) => (
              <tr key={b.source + b.destination}>
                <th scope="row">
                  Bind mount
                  <small className="row-detail mono">{b.destination}</small>
                </th>
                <td className="mono">{b.source}</td>
                <td>
                  {b.action === "restore" ? (
                    <>
                      Into <span className="mono">{b.target}</span>
                    </>
                  ) : (
                    "Mounted as it is (not data)"
                  )}
                </td>
                <td>{b.action === "restore" ? bytes(b.bytes) : "—"}</td>
              </tr>
            ))}
            {plan.networks.map((n) => (
              <tr key={n.name}>
                <th scope="row">Network</th>
                <td className="mono">{n.name}</td>
                <td>{n.action === "join" ? "Joined" : "Created (bridge)"}</td>
                <td>—</td>
              </tr>
            ))}
            {plan.ports.length > 0 && (
              <tr>
                <th scope="row">Ports</th>
                <td className="mono">{plan.ports.join(", ")}</td>
                <td>Published</td>
                <td>—</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
