import { useEffect, useState } from "react";
import { Copy } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";

type Webhook = { path: string; secretSet: boolean; secret?: string };

// WebhookAddress is where a tenant's saved Webhook node answers, with its
// signing secret, shown once when it is made. On the platform the Routes
// page has both.
export function WebhookAddress({
  flowId,
  node,
  signed,
  readOnly,
}: {
  flowId?: string;
  node: string;
  signed: boolean;
  readOnly?: boolean;
}) {
  const [hook, setHook] = useState<Webhook | null>(null);
  const [secret, setSecret] = useState("");
  const [error, setError] = useState("");
  const path = flowId
    ? `/flows/${encodeURIComponent(flowId)}/nodes/${encodeURIComponent(node)}/webhook`
    : "";
  const load = () => {
    if (!path || readOnly) return;
    api<Webhook>(path)
      .then((h) => {
        setHook(h);
        setError("");
      })
      .catch(() => setHook(null));
  };
  useEffect(() => {
    setSecret("");
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path]);
  useLive(path ? ["api:/flows/" + flowId] : [], load);
  if (readOnly) return null;
  if (!hook)
    return (
      <p className="muted small">
        Save the Flow to give this Webhook its address.
      </p>
    );
  const url = location.origin + hook.path;
  return (
    <div className="field nd-hook">
      <span className="field-label">Address</span>
      <code>{url}</code>
      <div className="nd-loaded-row">
        <button
          type="button"
          onClick={() => void navigator.clipboard?.writeText(url)}
        >
          <Copy size={14} aria-hidden="true" /> Copy Address
        </button>
        {signed && (
          <button
            type="button"
            onClick={() =>
              api<Webhook>(path + "/secret", "POST")
                .then((h) => {
                  setSecret(h.secret ?? "");
                  setHook({ ...h, secret: undefined });
                })
                .catch((e) => setError(message(e)))
            }
          >
            {hook.secretSet ? "Replace Signing Secret" : "Make Signing Secret"}
          </button>
        )}
      </div>
      {signed && !hook.secretSet && (
        <small className="status-text warn">
          Requests are refused until there is a signing secret.
        </small>
      )}
      {secret && (
        <small>
          The signing secret, shown once: <code>{secret}</code>
        </small>
      )}
      {error && <small className="status-text bad">{error}</small>}
    </div>
  );
}
