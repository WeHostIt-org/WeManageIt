import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useId, useState, type FormEvent } from "react";
import { Copy, RefreshCw } from "lucide-react";
import RowMenu from "../../components/RowMenu";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import { wikiHash } from "../../lib/wiki";
import {
  checkSummary,
  stepTone,
  type DockerCheck,
  type DockerHost,
  type DockerHostInput,
} from "./model";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

// The proxy's settings: a path allow-list of exactly what WeManageIt
// reads, nothing else and no writes. The image is pinned by digest.
const composeSnippet = `services:
  docker-socket-proxy:
    # Pinned by digest; update it deliberately.
    image: wollomatic/socket-proxy:1.13.1@sha256:3935b709275e4ec35d6ed5a5c4a1f0d01ed31eec5e7234efc3357ecd47689002
    restart: unless-stopped
    # nobody, and the docker group's ID on this host (getent group docker)
    user: "65534:999"
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges]
    command:
      - -listenip=0.0.0.0
      # WeManageIt Core's address as this host sees it
      - -allowfrom=10.0.0.2/32
      # Only these GET paths; every other path and method is refused
      - '-allowGET=/(v1\\.[0-9]+/)?(_ping|version|info|containers/json|containers/[a-zA-Z0-9][a-zA-Z0-9_.-]*/json)'
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
    ports:
      # A private address of this host, never 0.0.0.0
      - "10.0.0.5:2375:2375"
`;

const traefikSnippet = `# Traefik dynamic configuration: TLS with client certificates
# on its own entry point (for example :2376).
tcp:
  routers:
    docker-proxy:
      entryPoints: [docker-proxy]
      rule: HostSNI(\`docker.example.com\`)
      service: docker-proxy
      tls:
        certResolver: letsencrypt
        options: client-certificates
  services:
    docker-proxy:
      loadBalancer:
        servers:
          - address: "docker-socket-proxy:2375"
tls:
  options:
    client-certificates:
      minVersion: VersionTLS12
      clientAuth:
        caFiles: [/certs/wemanageit-client-ca.pem]
        clientAuthType: RequireAndVerifyClientCert
`;

const stunnelSnippet = `; stunnel: TLS with client certificates in front of a proxy
; published on 127.0.0.1:2375 only.
[docker-proxy]
accept = 0.0.0.0:2376
connect = 127.0.0.1:2375
cert = /etc/stunnel/server.pem
key = /etc/stunnel/server.key
CAfile = /etc/stunnel/wemanageit-client-ca.pem
verifyPeer = yes
sslVersionMin = TLSv1.2
`;

export default function DockerSockets({ role }: { role: Role }) {
  const admin = allows(role, "admin");
  const [hosts, setHosts] = useState<DockerHost[] | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<DockerHost | "new" | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [announce, setAnnounce] = useState("");
  const load = () => {
    if (!admin) return;
    api<DockerHost[]>("/uptime/docker-hosts")
      .then(setHosts)
      .catch((e) => setError(message(e)));
  };
  useEffect(load, [admin]);

  async function test(h: DockerHost) {
    setTesting(h.id);
    setError("");
    setAnnounce("");
    try {
      const c = await api<DockerCheck>(
        `/uptime/docker-hosts/${h.id}/test`,
        "POST",
      );
      setOpen(h.id);
      setAnnounce(`${h.name}: ${checkSummary(c).text}`);
      load();
    } catch (e) {
      setError(message(e));
    } finally {
      setTesting(null);
    }
  }
  async function remove(h: DockerHost) {
    if (
      !(await confirmAction({
        title: `Delete Docker Host “${h.name}”?`,
        confirmLabel: "Delete Host",
        danger: true,
      }))
    )
      return;
    try {
      await api("/uptime/docker-hosts/" + h.id, "DELETE");
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  const addButton = admin && (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      Add Host
    </button>
  );
  if (!admin)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader title="Docker Sockets" />
        <p className="st-quiet">
          Docker socket hosts are managed by administrators.
        </p>
      </div>
    );
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Docker Sockets"
        meta={
          <HelpTip as="span" doc="status">
            Watch containers on Docker hosts {currentEdition().product} does not
            manage, through a read-only socket proxy
          </HelpTip>
        }
        actions={addButton}
      />
      <ErrorBox error={error} />
      <p className="sr-only" aria-live="polite">
        {announce}
      </p>
      {hosts && hosts.length === 0 ? (
        <Empty
          title="No Docker Socket Hosts"
          action={addButton}
          secondary={
            <a href={wikiHash("status", "docker-socket-proxy")}>
              Proxy Setup Guide
            </a>
          }
        >
          Add a Docker host you cannot install an agent on.{" "}
          {currentEdition().product} only reads its containers&apos; state.
        </Empty>
      ) : (
        <Panel
          title="Hosts"
          flush
          meta={
            <a href={wikiHash("status", "docker-socket-proxy")}>
              Proxy Setup Guide
            </a>
          }
        >
          <div className="table-scroll">
            <table className="st-table st-sockets">
              <thead>
                <tr>
                  <th scope="col">Host</th>
                  <th scope="col">Last test</th>
                  <th scope="col" className="num">
                    Monitors
                  </th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {!hosts && (
                  <tr>
                    <td colSpan={4} className="st-quiet">
                      <LoadingPlaceholder
                        label="Loading…"
                        rows={3}
                        columns={4}
                        inset
                      />
                    </td>
                  </tr>
                )}
                {hosts?.map((h) => (
                  <HostRows
                    key={h.id}
                    host={h}
                    open={open === h.id}
                    testing={testing === h.id}
                    onToggle={() => setOpen(open === h.id ? null : h.id)}
                    onTest={() => test(h)}
                    onEdit={() => setEditing(h)}
                    onRemove={() => remove(h)}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <HostEditor
          host={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => load()}
        />
      )}
    </div>
  );
}

function HostRows({
  host: h,
  open,
  testing,
  onToggle,
  onTest,
  onEdit,
  onRemove,
}: {
  host: DockerHost;
  open: boolean;
  testing: boolean;
  onToggle: () => void;
  onTest: () => void;
  onEdit: () => void;
  onRemove: () => void;
}) {
  const detailsId = useId();
  const summary = h.check && checkSummary(h.check);
  return (
    <>
      <tr>
        <th scope="row">
          <button type="button" className="row-link" onClick={onEdit}>
            {h.name}
          </button>
          <small className="st-target">
            <code>{h.url}</code>
            {" · "}
            {h.plain ? (
              <span className="st-plain">Unencrypted to a public address</span>
            ) : h.url.startsWith("https://") ? (
              h.hasCertificate ? (
                "TLS, client certificate"
              ) : (
                "TLS, no client certificate"
              )
            ) : (
              "Plain TCP, private address"
            )}
          </small>
        </th>
        <td>
          {summary && h.checkedAt ? (
            <span className="st-socket-result">
              <Status tone={summary.tone}>{summary.text}</Status>
              <small className="st-target">
                <Ago at={h.checkedAt} />
                {" · "}
                <button
                  type="button"
                  aria-expanded={open}
                  aria-controls={detailsId}
                  onClick={onToggle}
                >
                  {open ? "Hide Steps" : "Show Steps"}
                  <span className="sr-only"> for {h.name}</span>
                </button>
              </small>
            </span>
          ) : (
            <Status tone="unknown">Not tested</Status>
          )}
        </td>
        <td className="num">{h.monitors}</td>
        <td className="st-socket-actions">
          <div className="st-socket-buttons">
            <button type="button" onClick={onTest} disabled={testing}>
              <RefreshCw
                size={15}
                aria-hidden="true"
                className={testing ? "spin" : ""}
              />
              {testing ? "Testing…" : "Test"}
              <span className="sr-only"> {h.name}</span>
            </button>
            <RowMenu
              label={h.name}
              actions={[
                { label: "Edit", onSelect: onEdit },
                { label: "Delete", danger: true, onSelect: onRemove },
              ]}
            />
          </div>
        </td>
      </tr>
      {open && h.check && (
        <tr className="st-socket-steps" id={detailsId}>
          <td colSpan={4}>
            <Steps check={h.check} />
          </td>
        </tr>
      )}
    </>
  );
}

// Steps lists a test's checks, each with its state in words.
function Steps({ check }: { check: DockerCheck }) {
  return (
    <ol className="st-steps">
      {check.steps.map((s) => (
        <li key={s.id} className={"st-step " + s.state}>
          <Status tone={stepTone[s.state]}>{s.name}</Status>
          <span>{s.message}</span>
        </li>
      ))}
    </ol>
  );
}

function Snippet({ label, text }: { label: string; text: string }) {
  const [copied, setCopied] = useState("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied("Copied");
    } catch {
      setCopied("Select the text to copy it; the clipboard is blocked.");
    }
    setTimeout(() => setCopied(""), 2500);
  }
  return (
    <div className="st-snippet">
      <div className="st-snippet-head">
        <span>{label}</span>
        <button type="button" onClick={copy}>
          <Copy size={14} aria-hidden="true" />
          {copied || "Copy"}
          <span className="sr-only"> {label}</span>
        </button>
      </div>
      <pre className="st-code" tabIndex={0}>
        {text}
      </pre>
    </div>
  );
}

function HostEditor({
  host,
  onClose,
  onSaved,
}: {
  host: DockerHost | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [saved, setSaved] = useState<DockerHost | null>(host);
  const [h, setH] = useState<DockerHostInput>({
    name: host?.name ?? "",
    url: host?.url ?? "tcp://",
    certificate: "",
    key: "",
    ca: "",
    clear: [],
    version: host?.version ?? 0,
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [check, setCheck] = useState<DockerCheck | null>(host?.check ?? null);
  const set = (patch: Partial<DockerHostInput>) =>
    setH((x) => ({ ...x, ...patch }));
  const tls = h.url.trim().startsWith("https://");
  const toggleClear = (k: "certificate" | "key" | "ca", on: boolean) =>
    set({ clear: on ? [...h.clear, k] : h.clear.filter((x) => x !== k) });

  async function save(andTest: boolean) {
    setBusy(true);
    setError("");
    try {
      const body = tls ? h : { ...h, certificate: "", key: "", ca: "" };
      const next = await api<DockerHost>(
        saved ? "/uptime/docker-hosts/" + saved.id : "/uptime/docker-hosts",
        saved ? "PUT" : "POST",
        { ...body, version: saved?.version ?? 0 },
      );
      setSaved(next);
      setH((x) => ({
        ...x,
        certificate: "",
        key: "",
        ca: "",
        clear: [],
        version: next.version,
      }));
      onSaved();
      if (andTest) {
        setCheck(null);
        setTesting(true);
        setCheck(
          await api<DockerCheck>(
            `/uptime/docker-hosts/${next.id}/test`,
            "POST",
          ),
        );
        onSaved();
      } else onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
      setTesting(false);
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    void save(true);
  }
  const summary = check && checkSummary(check);
  const secret = (
    k: "certificate" | "key" | "ca",
    label: string,
    has: boolean | undefined,
    hint: string,
  ) => (
    <Field helpDoc="status" label={label} hint={hint}>
      <textarea
        rows={3}
        spellCheck={false}
        autoComplete="off"
        className="st-pem"
        value={h[k]}
        disabled={h.clear.includes(k)}
        placeholder={
          has ? "Stored; leave empty to keep it" : "-----BEGIN …-----"
        }
        onChange={(e) => set({ [k]: e.target.value })}
      />
      {has && (
        <label className="check st-clear">
          <input
            type="checkbox"
            checked={h.clear.includes(k)}
            onChange={(e) => toggleClear(k, e.target.checked)}
          />
          Remove the stored value
        </label>
      )}
    </Field>
  );
  return (
    <Modal
      title={host ? "Edit Docker Host" : "Add a Docker Host"}
      onClose={onClose}
      wide
    >
      <form className="st-socket-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <p className="st-quiet">
          {currentEdition().product} only sends <code>GET</code> to{" "}
          <code>/_ping</code>, <code>/version</code>, <code>/info</code>,{" "}
          <code>/containers/json</code> and{" "}
          <code>/containers/&lt;id&gt;/json</code>, whatever the proxy allows.
          For hosts you control, an agent is the better choice: it is encrypted,
          needs no open port and can manage the host too.
        </p>
        <details className="st-details" open={!host}>
          <summary>Set Up the Proxy on the Host</summary>
          <p className="st-quiet">
            Run <code>wollomatic/socket-proxy</code> with this path allow-list.
            Proxies that only switch whole sections on, such as{" "}
            <code>tecnativa/docker-socket-proxy</code> with{" "}
            <code>CONTAINERS=1</code>, also pass reads of containers&apos;
            files, exports and attach, and fail Test connection. Bind it to a
            private address that {currentEdition().product} can reach, never to
            every address.
          </p>
          <Snippet label="compose.yaml" text={composeSnippet} />
          <details className="st-details st-nested">
            <summary>Across the Internet: TLS with Client Certificates</summary>
            <p className="st-quiet">
              Publish the proxy on 127.0.0.1 or an internal network only, put a
              TLS terminator in front that requires a client certificate, and
              save the host as <code>https://</code> with that certificate
              below.
            </p>
            <Snippet label="Traefik TCP router" text={traefikSnippet} />
            <Snippet label="stunnel.conf" text={stunnelSnippet} />
          </details>
        </details>
        <div className="form-grid">
          <Field label="Name">
            <input
              value={h.name}
              required
              maxLength={80}
              placeholder="Office NAS"
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="status"
            label="Address"
            hint="tcp://host:port for a proxy on a private network, or https://host:port behind TLS."
          >
            <input
              value={h.url}
              required
              spellCheck={false}
              autoCapitalize="off"
              placeholder="tcp://10.0.0.5:2375"
              onChange={(e) => set({ url: e.target.value })}
            />
          </Field>
        </div>
        {tls && (
          <div className="form-grid">
            {secret(
              "certificate",
              "Client certificate",
              saved?.hasCertificate,
              "PEM. Stored encrypted and never shown again.",
            )}
            {secret(
              "key",
              "Client key",
              saved?.hasKey,
              "PEM, the certificate's private key.",
            )}
            {secret(
              "ca",
              "CA",
              saved?.hasCa,
              "PEM. Optional when the server's certificate is publicly trusted.",
            )}
          </div>
        )}
        {(testing || check) && (
          <section className="st-socket-test" aria-live="polite">
            <h3 className="st-subhead">Test Connection</h3>
            {testing ? (
              <p className="st-quiet">Testing…</p>
            ) : (
              check &&
              summary && (
                <>
                  <p className="st-verdict">
                    <Status tone={summary.tone}>{summary.text}</Status>
                  </p>
                  <Steps check={check} />
                </>
              )
            )}
          </section>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {check ? "Close" : "Cancel"}
          </button>
          <Button
            busyLabel="Saving…"
            type="button"
            disabled={busy}
            onClick={() => save(false)}
          >
            Save
          </Button>
          <button type="submit" className="primary" disabled={busy}>
            {testing ? "Testing…" : busy ? "Saving…" : "Save and Test"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
