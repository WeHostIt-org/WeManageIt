import { useEffect, useState } from "react";
import {
  Download,
  KeyRound,
  LockOpen,
  RotateCcw,
  Trash2,
  Upload,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import { Badge, ErrorBox, Modal, TableWrap } from "../../components/ui";
import {
  createStateToken,
  loadOutputs,
  loadState,
  removeStateToken,
  renewStateToken,
  rollbackState,
  showValue,
  stateUrl,
  unlockState,
  uploadState,
  type Environment,
  type Outputs,
  type StateOverview,
} from "./api";

const sourceLabel: Record<string, string> = {
  apply: "Apply",
  upload: "Import",
  client: "Client",
  rollback: "Rollback",
  interrupted: "Interrupted Apply",
};

/** StateDialog shows an environment's outputs and, with built-in state,
 * its versions, lock and state tokens: download, import, roll back,
 * unlock, and the steps to move state from another backend. Each action
 * needs its own right; changes ask for a recent sign-in. */
export function StateDialog({
  env,
  onClose,
}: {
  env: Environment;
  onClose: () => void;
}) {
  const [state, setState] = useState<StateOverview | null>(null),
    [outputs, setOutputs] = useState<Outputs | null>(null),
    [outputsError, setOutputsError] = useState(""),
    [token, setToken] = useState<{ token: string; path: string } | null>(null),
    [tokenName, setTokenName] = useState(""),
    [tokenDays, setTokenDays] = useState(90),
    [replace, setReplace] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setState(await loadState(env.id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
    loadOutputs(env.id)
      .then((o) => {
        setOutputs(o);
        setOutputsError("");
      })
      .catch((e) => setOutputsError(message(e)));
  }
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [env.id]);
  async function act(f: () => Promise<unknown>, done: string) {
    try {
      await f();
      setNotice(done);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function importFile(file: File) {
    let parsed: unknown;
    try {
      parsed = JSON.parse(await file.text());
    } catch {
      setError(
        "The file is not JSON: give the state as `tofu state pull` prints it.",
      );
      return;
    }
    await act(
      () => uploadState(env.id, parsed, replace),
      "The state was imported as the newest version.",
    );
  }
  const builtin = state?.backend === "builtin";
  const versions = state?.versions ?? [];
  const base = location.origin + (state?.path ?? "");
  return (
    <Modal
      closeOnBackdrop={false}
      title={"State of " + env.name}
      onClose={onClose}
      wide
    >
      <div className="iac-review">
        <ErrorBox error={error} />
        {notice && <p role="status">{notice}</p>}
        <h4>Outputs</h4>
        {outputsError ? (
          <p className="muted">{outputsError}</p>
        ) : (outputs?.values ?? []).length === 0 ? (
          <p>No apply has recorded outputs yet.</p>
        ) : (
          <ul className="iac-changes">
            {outputs!.values!.map((o) => (
              <li key={o.name}>
                <code>{o.name}</code>{" "}
                {o.sensitive ? (
                  <Badge tone="neutral">Sensitive, Not Shown</Badge>
                ) : (
                  <span>{showValue(o.value)}</span>
                )}
              </li>
            ))}
          </ul>
        )}
        {state && !builtin && (
          <p>
            This environment keeps its state in the repository&apos;s backend.
            Choose Built-In State when editing the environment to keep it in
            WeManageIt instead.
          </p>
        )}
        {builtin && (
          <>
            <h4>Lock</h4>
            {state?.lock ? (
              <p>
                <Badge tone="warn">Locked</Badge> by {state.lock.holder} since{" "}
                {formatDateTime(state.lock.createdAt)}.{" "}
                <button
                  onClick={async () => {
                    if (
                      await confirmAction({
                        title: "Unlock the State?",
                        body: "Unlock only when no one is writing the state. After an apply whose outcome is unknown, check the resources at the provider first.",
                        confirmLabel: "Unlock State",
                        danger: true,
                      })
                    )
                      void act(
                        () => unlockState(env.id),
                        "The state was unlocked.",
                      );
                  }}
                >
                  <LockOpen size={16} />
                  Unlock
                </button>
              </p>
            ) : (
              <p>Not locked.</p>
            )}
            <h4>Versions</h4>
            {versions.length === 0 ? (
              <p>No state yet. Import one below, or apply a plan.</p>
            ) : (
              <TableWrap label="State versions">
                <table className="iac-table">
                  <thead>
                    <tr>
                      <th scope="col">Serial</th>
                      <th scope="col">From</th>
                      <th scope="col">Stored</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {versions.map((v, i) => (
                      <tr key={v.id}>
                        <td>{v.serial}</td>
                        <td>
                          {sourceLabel[v.source] ?? v.source}
                          <small className="iac-sub">{v.createdBy}</small>
                        </td>
                        <td>{formatDateTime(v.createdAt)}</td>
                        <td>
                          <span className="iac-actions">
                            <a
                              href={stateUrl(env.id, v.id)}
                              download
                              aria-label={`Download serial ${v.serial}`}
                            >
                              <Download size={16} aria-hidden="true" /> Download
                            </a>
                            {i > 0 && (
                              <button
                                aria-label={`Roll back to serial ${v.serial}`}
                                onClick={async () => {
                                  if (
                                    await confirmAction({
                                      title: `Roll Back to Serial ${v.serial}?`,
                                      body: "This version becomes the newest again, with the next serial. Plans and clients then use it; resources are not changed until the next apply.",
                                      confirmLabel: "Roll Back",
                                      danger: true,
                                    })
                                  )
                                    void act(
                                      () => rollbackState(env.id, v.id),
                                      "The state was rolled back.",
                                    );
                                }}
                              >
                                <RotateCcw size={16} />
                                Roll Back
                              </button>
                            )}
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
            <p className="help-text">
              Versions hold secret values: downloads and changes need the Handle
              Infrastructure State right and are audited.
            </p>
            <h4>Import or Move a State</h4>
            <ol>
              <li>
                In a checkout that uses the old backend, run{" "}
                <code>tofu state pull &gt; terraform.tfstate</code>.
              </li>
              <li>Import that file here. The state must not be locked.</li>
              <li>
                Plan this environment. WeManageIt replaces the repository&apos;s
                backend block for its runs; remove it from the repository when
                nothing else uses the old backend.
              </li>
            </ol>
            <label className="iac-check">
              <input
                type="checkbox"
                checked={replace}
                onChange={(e) => setReplace(e.target.checked)}
              />
              <span>
                Replace Even if the Lineage Differs or the Serial Is Older
              </span>
            </label>
            <label className="iac-upload">
              <Upload size={16} aria-hidden="true" />
              <span>Import State File</span>
              <input
                type="file"
                accept=".tfstate,.json,application/json"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = "";
                  if (f) void importFile(f);
                }}
              />
            </label>
            <h4>State Tokens</h4>
            <p>
              Clients outside WeManageIt use the HTTP backend at{" "}
              <code>{base}</code> with any user name and a token as the
              password, and set <code>lock_address</code> and{" "}
              <code>unlock_address</code> to the same address.
            </p>
            {(state?.tokens ?? []).length > 0 && (
              <ul className="iac-changes">
                {state!.tokens!.map((t) => (
                  <li key={t.id}>
                    <KeyRound size={16} aria-hidden="true" /> {t.name}{" "}
                    <span className="muted">
                      {t.lastUsed
                        ? "used " + formatDateTime(t.lastUsed)
                        : "never used"}
                      {", "}
                      {new Date(t.expiresAt).getTime() < Date.now()
                        ? "expired " + formatDateTime(t.expiresAt)
                        : "expires " + formatDateTime(t.expiresAt)}
                    </span>{" "}
                    <button
                      aria-label={`Renew token ${t.name} for ${tokenDays} days`}
                      onClick={() =>
                        void act(
                          () => renewStateToken(t.id, tokenDays),
                          "The token was renewed.",
                        )
                      }
                    >
                      <RotateCcw size={16} />
                      Renew
                    </button>{" "}
                    <button
                      aria-label={`Remove token ${t.name}`}
                      onClick={() =>
                        void act(
                          () => removeStateToken(t.id),
                          "The token was removed.",
                        )
                      }
                    >
                      <Trash2 size={16} />
                      Remove
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <form
              className="iac-toolbar"
              onSubmit={(e) => {
                e.preventDefault();
                void act(async () => {
                  setToken(
                    await createStateToken(env.id, tokenName, tokenDays),
                  );
                  setTokenName("");
                }, "");
              }}
            >
              <label htmlFor="iac-token-name">Token Name</label>
              <input
                id="iac-token-name"
                required
                maxLength={60}
                value={tokenName}
                onChange={(e) => setTokenName(e.target.value)}
              />
              <label htmlFor="iac-token-days">Lifetime in Days</label>
              <input
                id="iac-token-days"
                type="number"
                min={1}
                max={365}
                required
                value={tokenDays}
                onChange={(e) => setTokenDays(Number(e.target.value))}
              />
              <button type="submit">
                <KeyRound size={16} />
                Make Token
              </button>
            </form>
            {token && (
              <p role="status">
                Copy this token now; it is not shown again:{" "}
                <code className="iac-secret">{token.token}</code>
              </p>
            )}
          </>
        )}
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Modal>
  );
}
