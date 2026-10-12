import { useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

export type Connector = {
  siteId: string;
  environmentId: string;
  container: string;
  image: string;
  adopted: boolean;
  secretValue: string;
  state: string;
  detail: string;
  deployedAt: string | null;
  rotatedAt: string | null;
  running: boolean | null;
  online: boolean | null;
  version: string;
};
type Environment = { id: string; name: string };

const stateTone = (s: string) =>
  s === "running" || s === "adopted" ? "good" : s === "failed" ? "bad" : "warn";

// ConnectorCell shows a site's connector: deployed or adopted, its state,
// image and container, with what can be done to it.
export function ConnectorCell({
  connector,
  siteName,
  canAdopt,
  onAction,
}: {
  connector?: Connector;
  siteName: string;
  canAdopt: boolean;
  onAction: (action: "rotate" | "update" | "adopt") => void;
}) {
  if (!connector)
    return canAdopt ? (
      <button
        onClick={() => onAction("adopt")}
        aria-label={"Adopt connector for " + siteName}
      >
        Adopt connector
      </button>
    ) : (
      <span className="muted">Not managed here</span>
    );
  return (
    <>
      <Badge tone={stateTone(connector.state)}>{connector.state}</Badge>{" "}
      <span className="mono">{connector.image}</span>
      <div className="muted">
        {connector.container}
        {connector.running === false && " · not running"}
        {connector.adopted
          ? " · adopted as it was"
          : connector.rotatedAt
            ? " · rotated " + new Date(connector.rotatedAt).toLocaleDateString()
            : ""}
        {connector.detail &&
          connector.state !== "running" &&
          " · " + connector.detail}
      </div>
      {!connector.adopted && (
        <>
          <button
            onClick={() => onAction("rotate")}
            aria-label={"Rotate credentials for " + siteName}
          >
            Rotate credentials
          </button>{" "}
          <button
            onClick={() => onAction("update")}
            aria-label={"Update connector for " + siteName}
          >
            Update
          </button>
        </>
      )}
    </>
  );
}

// SiteAction rotates credentials, updates the image, or adopts an existing
// connector for one site.
export function SiteAction({
  connectionId,
  siteId,
  siteName,
  action,
  environmentId,
  onClose,
  onQueued,
}: {
  connectionId: string;
  siteId: string;
  siteName: string;
  action: "rotate" | "update" | "adopt";
  environmentId: string;
  onClose: () => void;
  onQueued: (note: string) => void;
}) {
  const [newtId, setNewtId] = useState(""),
    [secret, setSecret] = useState(""),
    [image, setImage] = useState(""),
    [container, setContainer] = useState(""),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const base = `/pangolin/connections/${connectionId}/sites/${siteId}/`;
      if (action === "adopt") {
        await api(base + "adopt", "POST", { environmentId, container });
        onQueued("Adopted " + container + " for " + siteName);
      } else {
        const job = await api<{ id: string }>(
          base + action,
          "POST",
          action === "rotate" ? { newtId, secret } : { image },
        );
        onQueued(
          (action === "rotate"
            ? "Rotating credentials"
            : "Updating the connector") +
            " as execution " +
            job.id.slice(0, 8),
        );
      }
    } catch (e) {
      setError(message(e));
    }
  }
  const titles = {
    rotate: "Rotate credentials for " + siteName,
    update: "Update the connector for " + siteName,
    adopt: "Adopt the connector for " + siteName,
  };
  return (
    <Modal title={titles[action]} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        {action === "rotate" && (
          <>
            <p className="muted">
              Regenerate the site's credentials in Pangolin (the site's
              Credentials page); its Integration API cannot. Enter what it
              shows: the secret is saved in secret storage and the connector is
              redeployed with it. The previous connector is kept stopped until
              the new one is online.
            </p>
            <Field label="Newt ID" hint="Empty keeps the current ID.">
              <input
                className="mono"
                value={newtId}
                onChange={(e) => setNewtId(e.target.value)}
              />
            </Field>
            <Field label="Secret">
              <input
                type="password"
                autoComplete="new-password"
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
                required
              />
            </Field>
          </>
        )}
        {action === "update" && (
          <Field
            label="Image"
            hint="With a version tag or digest, such as fosrl/newt:1.17.0."
          >
            <input
              className="mono"
              value={image}
              onChange={(e) => setImage(e.target.value)}
              required
            />
          </Field>
        )}
        {action === "adopt" && (
          <>
            <p className="muted">
              Record a connector already running on the linked server. Its
              configuration is left as it is, and nothing is published.
            </p>
            <Field label="Container">
              <input
                className="mono"
                value={container}
                onChange={(e) => setContainer(e.target.value)}
                required
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit">
            {action === "rotate"
              ? "Rotate"
              : action === "update"
                ? "Update"
                : "Adopt"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ProvisionSite creates a site for a server and deploys its connector.
export function ProvisionSite({
  connectionId,
  envs,
  onClose,
  onQueued,
}: {
  connectionId: string;
  envs: Environment[];
  onClose: () => void;
  onQueued: (note: string) => void;
}) {
  const [name, setName] = useState(""),
    [environmentId, setEnvironmentId] = useState(envs[0]?.id ?? ""),
    [network, setNetwork] = useState(""),
    [image, setImage] = useState(""),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const job = await api<{ id: string }>(
        `/pangolin/connections/${connectionId}/sites`,
        "POST",
        { name, environmentId, network, image },
      );
      onQueued("Creating site " + name + " as execution " + job.id.slice(0, 8));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Create a site" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          Pangolin creates the site with fresh credentials; the secret is kept
          in secret storage and the connector runs on the server you choose.
          Nothing is published through it until you publish a workload.
        </p>
        <Field label="Site name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label="Server">
          <select
            value={environmentId}
            onChange={(e) => setEnvironmentId(e.target.value)}
          >
            {envs.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Docker network"
          hint="Optional: the network of the workloads it will reach by name."
        >
          <input
            className="mono"
            value={network}
            onChange={(e) => setNetwork(e.target.value)}
          />
        </Field>
        <Field
          label="Connector image"
          hint="Empty: the pinned default Newt release."
        >
          <input
            className="mono"
            value={image}
            onChange={(e) => setImage(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit">
            Create site
          </button>
        </div>
      </form>
    </Modal>
  );
}
