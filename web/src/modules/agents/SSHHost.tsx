import { Button } from "../../components/Button";
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Facts, Status } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type SSHHost = {
  environmentId: string;
  state: "none" | "pending" | "ready" | "failed" | "removed";
  port: number;
  principals: string[];
  certExpires?: string;
  logins: string[];
  requireSsh: boolean;
  lastError?: string;
  updatedBy?: string;
  updatedAt?: string;
  enabled: boolean;
};

const states: Record<
  SSHHost["state"],
  [string, "good" | "warn" | "bad" | "neutral"]
> = {
  none: ["Not set up", "neutral"],
  pending: ["Setting up", "warn"],
  ready: ["Set up", "good"],
  failed: ["Failed", "bad"],
  removed: ["Removed", "neutral"],
};

// SSHHostDialog sets a Server up for SSH Login terminals: a host
// certificate from step-ca and the logins the SSH Login rules allow.
export function SSHHostDialog({
  server,
  onClose,
}: {
  server: { id: string; name: string };
  onClose: () => void;
}) {
  const [h, setH] = useState<SSHHost | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const path = "/servers/" + server.id + "/ssh";
  const load = useCallback(
    () =>
      api<SSHHost>(path)
        .then((x) => {
          setH(x);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [path],
  );
  useEffect(() => void load(), [load]);
  useLive(["api:" + path, "api:/addons/step-ca", "api:/ssh-logins"], load);
  async function run(method: string, body?: unknown) {
    setBusy(true);
    setError("");
    try {
      setH(await api<SSHHost>(path, method, body));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const [label, tone] = h ? states[h.state] : ["Loading…", "neutral" as const];
  return (
    <Modal title={"SSH Certificates · " + server.name} onClose={onClose}>
      <HelpTip doc="agents" className="muted">
        SSH Login terminals log in to this Server&rsquo;s sshd with certificates
        from step-ca that last 5 minutes.
      </HelpTip>
      <p className="muted">
        First run the installer on the Server with{" "}
        <code>--update-options --ssh-certificates</code> (and its other
        options).
      </p>
      <ErrorBox error={error} />
      {h && !h.enabled && (
        <p>
          <Status tone="warn">
            Turn on step-ca for SSH Logins first (Marketplace › Core Add-Ons ›
            step-ca).
          </Status>
        </p>
      )}
      {h && (
        <Facts
          items={[
            ["State", <Status tone={tone}>{label}</Status>],
            [
              "Host Names",
              h.principals.length ? h.principals.join(", ") : undefined,
            ],
            ["sshd Port", h.state === "ready" ? String(h.port) : undefined],
            [
              "Host Certificate Expires",
              h.certExpires ? formatDate(h.certExpires) : undefined,
            ],
            [
              "Logins",
              h.state === "ready"
                ? h.logins.join(", ") ||
                  "None (add SSH Login rules in Terminals)"
                : undefined,
            ],
            ["Problem", h.lastError || undefined],
            [
              "Changed",
              h.updatedAt ? (
                <>
                  <Ago at={h.updatedAt} /> by {h.updatedBy}
                </>
              ) : undefined,
            ],
          ]}
        />
      )}
      {h?.state === "ready" && (
        <label className="check">
          <input
            type="checkbox"
            checked={h.requireSsh}
            disabled={busy}
            onChange={(e) => void run("PUT", { requireSsh: e.target.checked })}
          />
          <span>
            <strong>Require SSH Login</strong> · refuse host shells on this
            Server, so every terminal runs as a Unix user a rule allows
          </span>
        </label>
      )}
      <div className="form-actions">
        {h && (h.state === "ready" || h.state === "failed") && (
          <Button
            busyLabel="Removing…"
            type="button"
            className="danger"
            disabled={busy}
            onClick={() => run("DELETE")}
          >
            Remove SSH Certificates
          </Button>
        )}
        <button
          type="button"
          className="primary"
          disabled={busy || !h?.enabled}
          onClick={() => void run("POST", {})}
        >
          {h?.state === "ready" ? "Renew Now" : "Set Up SSH Certificates"}
        </button>
      </div>
    </Modal>
  );
}
