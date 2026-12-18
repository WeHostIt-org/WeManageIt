import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

export type Gateway = {
  installation: string;
  name: string;
  environment: string;
  address: string;
  local: boolean;
  source?: string;
  relay?: string;
  status: string;
  detail: string;
};
export type GatewayConfig = {
  installation: string;
  relayAddress: string;
  sourceAddress: string;
  fingerprint: string;
  updatedBy?: string;
  updatedAt?: string;
};
export type GatewayView = {
  settings: GatewayConfig;
  gateways: Gateway[];
  ready: boolean;
  problem?: string;
  relayInUse?: string;
  sourceInUse?: string;
};

export const loadGateway = () => api<GatewayView>("/remote/gateway");
export const saveGateway = (s: GatewayConfig) =>
  api<GatewayView>("/remote/gateway", "PUT", s);

/** GatewaySettings chooses the guacd add-on RDP and VNC connections open
 * through, and how it reaches Core's relay. Administrators only. */
export default function GatewaySettings({ onClose }: { onClose: () => void }) {
  const [view, setView] = useState<GatewayView | null>(null),
    [form, setForm] = useState<GatewayConfig>({
      installation: "",
      relayAddress: "",
      sourceAddress: "",
      fingerprint: "",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  useEffect(() => {
    loadGateway()
      .then((v) => {
        setView(v);
        setForm(v.settings);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const v = await saveGateway(form);
      setView(v);
      setForm(v.settings);
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Graphical Gateway" onClose={() => !busy && onClose()}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p className="help-text">
          RDP and VNC connections open in the browser through an installed guacd
          add-on. Core signs in for the person with the connection's Credential,
          which never reaches the browser, and guacd reaches the desktop through
          a one-time relay on Core and the Server's agent.
        </p>
        {view && (
          <p role="status">
            {view.ready ? (
              <Badge tone="ok">Ready</Badge>
            ) : (
              <Badge tone="warn">Not Ready</Badge>
            )}{" "}
            {view.problem}
          </p>
        )}
        <Field
          label="Gateway"
          hint={
            view && view.gateways.length === 0
              ? "No guacd add-on is installed. Install one under Add-ons on a Server that Core reaches on a private address."
              : "The guacd add-on to use. Leave empty to turn graphical sessions off."
          }
          keepHint={!!view && view.gateways.length === 0}
        >
          <select
            value={form.installation}
            onChange={(e) => setForm({ ...form, installation: e.target.value })}
          >
            <option value="">Off</option>
            {view?.gateways.map((g) => (
              <option
                key={g.installation}
                value={g.installation}
                disabled={!g.address}
              >
                {g.name} on {g.environment}
                {g.address ? "" : " (Not Usable)"}
              </option>
            ))}
          </select>
        </Field>
        {view?.gateways
          .filter((g) => g.detail)
          .map((g) => (
            <p className="help-text" key={g.installation}>
              {g.name}: {g.detail}
            </p>
          ))}
        <Field
          label="Relay Address"
          hint="The address on Core that guacd connects to for each session: a loopback or private address. Leave empty to use the first address of the add-on's own network."
        >
          <input
            value={form.relayAddress}
            onChange={(e) => setForm({ ...form, relayAddress: e.target.value })}
            spellCheck={false}
            autoComplete="off"
            placeholder={view?.relayInUse || "From the add-on's network"}
          />
        </Field>
        <Field
          label="guacd Address"
          hint="The one address guacd connects from. The relay takes nothing from any other address, and only one connection per session. Leave empty to use guacd's address on its own network."
        >
          <input
            value={form.sourceAddress}
            onChange={(e) =>
              setForm({ ...form, sourceAddress: e.target.value })
            }
            spellCheck={false}
            autoComplete="off"
            placeholder={view?.sourceInUse || "From the add-on's network"}
          />
        </Field>
        <Field
          label="TLS Fingerprint"
          hint="The SHA-256 fingerprint of guacd's TLS certificate. Set, Core reaches guacd only over TLS with that certificate. A gateway on another server than Core needs it."
        >
          <input
            value={form.fingerprint}
            onChange={(e) => setForm({ ...form, fingerprint: e.target.value })}
            spellCheck={false}
            autoComplete="off"
            placeholder="Not set: Core's own server only"
          />
        </Field>
        {view?.ready && (
          <p className="muted">
            In use: relay on {view.relayInUse}, connections from{" "}
            {view.sourceInUse} only.
          </p>
        )}{" "}
        {saved && (
          <p className="muted" role="status">
            Saved.
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Close
          </button>
          <button className="primary" disabled={busy || !view}>
            Save Gateway
          </button>
        </div>
      </form>
    </Modal>
  );
}
