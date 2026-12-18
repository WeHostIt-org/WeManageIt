import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

export type Gateway = {
  installation: string;
  name: string;
  environment: string;
  address: string;
  status: string;
  detail: string;
};
export type GatewayConfig = {
  installation: string;
  relayAddress: string;
  sourceNetwork: string;
  updatedBy?: string;
  updatedAt?: string;
};
export type GatewayView = {
  settings: GatewayConfig;
  gateways: Gateway[];
  ready: boolean;
  problem?: string;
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
      relayAddress: "127.0.0.1",
      sourceNetwork: "127.0.0.1/32",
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
          hint="The address on Core that guacd connects to for each session: a loopback or private address. Use the Docker bridge address when guacd runs in a container on Core's host."
        >
          <input
            value={form.relayAddress}
            onChange={(e) => setForm({ ...form, relayAddress: e.target.value })}
            spellCheck={false}
            autoComplete="off"
            placeholder="127.0.0.1"
          />
        </Field>
        <Field
          label="Gateway Network"
          hint="Where guacd connects from, as an address or a network such as 172.17.0.0/16. The relay takes nothing from elsewhere."
        >
          <input
            value={form.sourceNetwork}
            onChange={(e) =>
              setForm({ ...form, sourceNetwork: e.target.value })
            }
            spellCheck={false}
            autoComplete="off"
            placeholder="127.0.0.1/32"
          />
        </Field>
        {saved && (
          <p className="help-text" role="status">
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
